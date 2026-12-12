package live

import (
	"context"
	"fmt"
	"time"

	"vicesub/internal/sub"
	"vicesub/internal/win"
)

type Options struct {
	Target     win.Process
	Paused     bool
	Background bool
	Styles     sub.Styles
}

type Status struct {
	Message  string
	PID      uint32
	Audio    AudioState
	Area     win.Area
	Plays    sub.Plays
	Dispatch sub.DispatchLog
	Failure  bool
}

type AudioState int

const (
	Connecting AudioState = iota
	Silent
	Receiving
	stalled
)

type audioMonitor struct {
	started, latest, sound time.Time
}

func (monitor *audioMonitor) observe(packet win.Packet) {
	monitor.latest = packet.Time
	for _, sample := range packet.PCM {
		if sample > .0001 || sample < -.0001 {
			monitor.sound = packet.Time
			break
		}
	}
}

func (monitor audioMonitor) state(now time.Time) AudioState {
	if now.Sub(monitor.started) >= 3*time.Second && now.Sub(monitor.latest) >= 3*time.Second {
		return stalled
	}
	if now.Sub(monitor.latest) >= time.Second {
		return Connecting
	}
	if now.Sub(monitor.sound) >= 3*time.Second {
		return Silent
	}
	return Receiving
}

func startCapture(parent context.Context, pid uint32) (chan win.Packet, chan error, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	packets := make(chan win.Packet, 96)
	stopped := make(chan error, 1)
	go func() { stopped <- win.Capture(ctx, pid, packets) }()
	return packets, stopped, cancel
}

func Run(ctx context.Context, dirs map[string]string, options Options, changes <-chan Options, send func(Status)) {
	engine, err := sub.Open(dirs)
	if err != nil {
		send(Status{Message: err.Error(), Failure: true})
		return
	}
	defer engine.Close()
	var status, last Status
	var packets chan win.Packet
	var stopped chan error
	var cancel context.CancelFunc
	var monitor audioMonitor
	var checkProcess, analyzed time.Time
	var pcm []float64
	reset := func() {
		pcm = pcm[:0]
		status.Plays = sub.Plays{}
		engine.Reset()
	}
	disconnect := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		reset()
		monitor = audioMonitor{}
		analyzed = time.Time{}
		packets = nil
		stopped = nil
		status = Status{}
	}
	defer disconnect()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case next := <-changes:
			if next.Target != options.Target || next.Paused != options.Paused {
				disconnect()
				checkProcess = time.Time{}
			}
			options = next
			if !options.Styles[sub.Police].Enabled {
				status.Dispatch = sub.DispatchLog{}
			}
		case err := <-stopped:
			disconnect()
			status.Message = fmt.Sprintf("音频连接失败，正在重试 · %v", err)
			checkProcess = time.Now().Add(3 * time.Second)
		case packet := <-packets:
			if packet.Gap || packet.Time.Sub(monitor.latest) > 300*time.Millisecond {
				reset()
			}
			monitor.observe(packet)
			pcm = append(pcm, packet.PCM...)
			if len(pcm) > sub.Buffer {
				pcm = pcm[len(pcm)-sub.Buffer:]
			}
			if packet.Time.Sub(analyzed) < engine.AnalysisInterval(options.Styles) || len(pcm) < sub.Rate/3 {
				continue
			}
			analyzed = packet.Time
			status.Plays, err = engine.Step(pcm, packet.Time, options.Styles)
			if err != nil {
				send(Status{Message: err.Error(), Failure: true})
				return
			}
			status.Dispatch.Update(status.Plays[sub.Police], time.Now(), options.Styles[sub.Police])
		case now := <-ticker.C:
			if options.Paused {
				status.Message = "已暂停采集"
			} else if !now.Before(checkProcess) {
				checkProcess = now.Add(600 * time.Millisecond)
				all, listErr := win.Processes()
				found := win.Find(all, options.Target)
				if found.ID != status.PID {
					disconnect()
				}
				switch {
				case listErr != nil:
					status.Message = listErr.Error()
				case found.ID == 0:
					status.Message = "等待 " + options.Target.Name + " 启动"
				case status.PID == 0:
					status.PID = found.ID
					monitor.started = now
					packets, stopped, cancel = startCapture(ctx, found.ID)
				}
			}
			if status.PID != 0 {
				status.Area = win.Locate(status.PID, options.Background)
				if now.Sub(monitor.latest) > 300*time.Millisecond {
					reset()
					status.Dispatch.Update(sub.Play{}, now, options.Styles[sub.Police])
				}
				status.Audio = monitor.state(now)
				switch status.Audio {
				case stalled:
					disconnect()
					status.Message = "未收到音频数据，正在重试"
					checkProcess = now.Add(600 * time.Millisecond)
				case Connecting:
					status.Message = fmt.Sprintf("正在连接音频 · PID %d", status.PID)
				case Silent:
					status.Message = fmt.Sprintf("等待游戏声音 · PID %d", status.PID)
				case Receiving:
					if status.Plays == (sub.Plays{}) {
						status.Message = fmt.Sprintf("已收到游戏声音，等待匹配字幕 · PID %d", status.PID)
					} else {
						status.Message = fmt.Sprintf("已匹配游戏音轨 · PID %d", status.PID)
					}
				}
			}
		}
		if last != status {
			send(status)
			last = status
		}
	}
}
