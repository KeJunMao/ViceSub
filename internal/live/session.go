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
	Area     win.Area
	Plays    sub.Plays
	Dispatch sub.DispatchLog
	Failure  bool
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
	var latest, checkProcess, analyzed time.Time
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
			if packet.Gap || packet.Time.Sub(latest) > 300*time.Millisecond {
				reset()
			}
			latest = packet.Time
			pcm = append(pcm, packet.PCM...)
			if len(pcm) > sub.Buffer {
				pcm = pcm[len(pcm)-sub.Buffer:]
			}
			if latest.Sub(analyzed) < engine.AnalysisInterval(options.Styles) || len(pcm) < sub.Rate/3 {
				continue
			}
			analyzed = latest
			status.Plays, err = engine.Step(pcm, latest, options.Styles)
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
				target := options.Target
				if status.PID != 0 {
					target.ID = status.PID
				}
				found := win.Find(all, target)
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
					status.Message = fmt.Sprintf("已连接 %s · PID %d", found.Name, found.ID)
					packets, stopped, cancel = startCapture(ctx, found.ID)
				}
			}
			if status.PID != 0 {
				status.Area = win.Locate(status.PID, options.Background)
				if now.Sub(latest) > 300*time.Millisecond {
					reset()
					status.Dispatch.Update(sub.Play{}, now, options.Styles[sub.Police])
				}
			}
		}
		if last != status {
			send(status)
			last = status
		}
	}
}
