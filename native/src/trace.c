#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdarg.h>
#include <stdio.h>
#include <string.h>
#include "trace.h"

enum { LOG_LIMIT = 32 * 1024 * 1024, NOISE_LIMIT = 24 };

enum RadioState {
    NO_PLAYER, NO_RECEIVER, NO_STATION, NOT_STARTED, RETUNING, NO_TRACK, LEFT_CAR, POWER_OFF, STATION_MISMATCH,
    NO_CLOCK, WAIT_CLOCK, BAD_LENGTH, PAST_END, NO_PROGRAM, CHECKING, DECODE_ERROR, SONG_MATCH, SOURCE_MATCH,
    PODCAST_MATCH, STATION_MATCH
};

typedef struct {
    uint64_t time;
    uint32_t stream;
    const wchar_t *label, *status;
} Activity;

typedef struct {
    uint32_t address;
    int cue;
    bool visible, held;
} CueState;

typedef struct {
    uint64_t reported, seen;
    SpeechMix mix;
    bool valid;
} MixState;

static struct {
    HANDLE file;
    char buffer[32768];
    unsigned used, written, marks, lost, skipped, noise, samples, advanced, misses;
    uint64_t now, next_scan, next_stats, next_view, next_radio, next_noise, next_flush;
    bool hidden, full, pool, incident;
    RadioTrace radio;
    enum RadioState radio_state;
    int position;
    Activity media, dispatch, recent;
    CueState cues[DISPATCH_ROWS + 1];
    MixState voices[CHANNEL_LIMIT];
    PaintTrace paint;
    TraceView panel;
} trace;

static const wchar_t *const categories[] = {
    L"路人", L"警员", L"调度中心", L"空中调度", L"航空无线电", L"警员无线电", L"电台节目", L"歌曲", L"音频"
};

static void flush(void)
{
    if (!trace.file || !trace.used)
        return;
    DWORD written;
    if (!WriteFile(trace.file, trace.buffer, trace.used, &written, NULL) || written != trace.used) {
        CloseHandle(trace.file);
        trace.file = NULL;
    } else {
        trace.written += written;
    }
    trace.used = 0;
}

void trace_write(const char *format, ...)
{
    if (!trace.file || trace.full)
        return;
    char line[768];
    va_list args;
    va_start(args, format);
    int length = vsnprintf(line, sizeof line - 1, format, args);
    va_end(args);
    if (length < 0)
        return;
    length = min(length, (int)sizeof line - 2);
    if (trace.written + trace.used + length + 64 >= LOG_LIMIT) {
        length = snprintf(line, sizeof line, "limit t=%llu bytes=%u", trace.now, LOG_LIMIT);
        trace.full = true;
    }
    line[length++] = '\n';
    if (trace.used + length > sizeof trace.buffer)
        flush();
    memcpy(trace.buffer + trace.used, line, length);
    trace.used += length;
    if (trace.full)
        flush();
}

bool trace_open(const wchar_t *root)
{
    memset(&trace, 0, sizeof trace);
    SYSTEMTIME time;
    GetLocalTime(&time);
    wchar_t path[1100];
    swprintf(path, 1100, L"%ls\\plugins\\ViceSubNative\\audio-trace-%04u%02u%02u-%02u%02u%02u-%03u-%lu.log",
             root, time.wYear, time.wMonth, time.wDay, time.wHour, time.wMinute, time.wSecond,
             time.wMilliseconds, GetCurrentProcessId());
    HANDLE file = CreateFileW(path, GENERIC_WRITE, FILE_SHARE_READ, NULL, CREATE_NEW, FILE_ATTRIBUTE_NORMAL, NULL);
    if (file == INVALID_HANDLE_VALUE)
        return false;
    trace.file = file;
    trace_write("start version=" VSN_VERSION " timeUnit=ms addressMissing=ffffffff scanMs=100");
    return true;
}

void trace_close(void)
{
    trace_write("stop t=%llu marks=%u lost=%u skipped=%u", trace.now, trace.marks, trace.lost, trace.skipped);
    flush();
    if (trace.file)
        CloseHandle(trace.file);
    trace.file = NULL;
}

static void mark_speech(const Playback *player, const Frame *live)
{
    for (unsigned lane = PRIMARY; lane < PROGRAM; ++lane) {
        const Caption *line = live->lines + lane;
        if (line->alpha <= 0)
            continue;
        bool field = lane < DISPATCH;
        const Recording *recording = field ? &player->voices[lane].recording :
                                             &player->dispatch[lane - DISPATCH].recording;
        bool held = !field && !player->dispatch[lane - DISPATCH].sample.id;
        trace_write("mark-line t=%llu id=%u lane=%s%u address=%08x kind=%u tag=%c held=%d lastDrawn=%d",
                    player->now, trace.marks, field ? "dialogue" : "dispatch", field ? lane : lane - DISPATCH,
                    recording->address, line->kind, line->speaker ? line->speaker : '-', held,
                    (trace.paint.painted & (1u << lane)) != 0);
    }
    for (unsigned channel = 0; channel < CHANNEL_LIMIT; ++channel) {
        const MixState *state = trace.voices + channel;
        if (!state->valid || player->now - state->seen > 6000)
            continue;
        const SpeechMix *mix = &state->mix;
        trace_write("mark-mix t=%llu id=%u ageMs=%llu channel=%u bank=%u index=%u voice=%08x context=%08x "
                    "speechMs=%u lpHz=%u hpHz=%u routing=%08x modes=%08x",
                    player->now, trace.marks, player->now - state->seen, channel, mix->bank, mix->index,
                    mix->voice, audio_context(mix->partial), mix->position, mix->low_pass, mix->high_pass,
                    mix->routing, mix->modes);
    }
}

void trace_input(unsigned key, const Playback *player, const Frame *live)
{
    if (key == 'D')
        trace.hidden = !trace.hidden;
    else if (key == 'M') {
        trace_write("mark t=%llu id=%u station=%08x track=%08x positionMs=%d incident=%d pendingLost=%u "
                    "receiver=%d meters=%.2f powered=%u model=%016llx",
                    player->now, ++trace.marks, trace.radio.station, trace.radio.track, trace.position,
                    trace.incident, trace.lost, trace.radio.receiver.selected, trace.radio.receiver.distance,
                    trace.radio.receiver.powered, trace.radio.receiver.model);
        mark_speech(player, live);
        trace.next_radio = trace.next_stats = trace.next_scan = 0;
        flush();
    }
    trace.next_view = 0;
}

static enum RadioState radio_state(const RadioTrace *radio)
{
    if (!radio->valid)
        return NO_PLAYER;
    if (radio->unavailable)
        return NO_RECEIVER;
    if (!radio->tuned)
        return NO_STATION;
    if (radio->retuning)
        return RETUNING;
    if (radio->vehicle && !radio->on)
        return POWER_OFF;
    if (!radio->started)
        return NOT_STARTED;
    if (!radio->track)
        return NO_TRACK;
    if (radio->left_vehicle && !radio->receiver.selected)
        return LEFT_CAR;
    if (radio->vehicle && radio->entity != radio->station)
        return STATION_MISMATCH;
    if (radio->waiting)
        return WAIT_CLOCK;
    if (radio->clock < 0)
        return NO_CLOCK;
    if (radio->address != UINT32_MAX && !radio->decoded)
        return DECODE_ERROR;
    if (radio->song != UINT32_MAX)
        return SONG_MATCH;
    if (radio->length <= 0)
        return BAD_LENGTH;
    if (radio->clock > radio->length)
        return PAST_END;
    if (radio->candidate == UINT32_MAX)
        return NO_PROGRAM;
    if (radio->address == UINT32_MAX)
        return CHECKING;
    if (radio->source == radio->address)
        return SOURCE_MATCH;
    return radio->podcast ? PODCAST_MATCH : STATION_MATCH;
}

void trace_radio(uint64_t now, RadioTrace radio)
{
    static const char *const states[] = {
        "player-unavailable", "no-receiver", "no-station", "not-started", "retuning", "no-track", "left-car", "power-off",
        "station-mismatch", "no-clock", "waiting-clock", "bad-length", "past-end", "no-program", "checking", "decode-error",
        "song", "resource+clock", "podcast", "station+duration"
    };
    static const char *const matches[] = {"ok", "no-duration-match", "other-station", "needs-source",
                                           "ambiguous", "podcast-rejected"};
    RadioTrace last = trace.radio;
    enum RadioState state = radio_state(&radio);
    bool same_state = trace.radio_state == state;
    int position = radio.clock < 0 ? -1 : (int)(radio.clock * 1000);
    bool rewound = position < trace.position;
    trace.radio = radio;
    trace.radio_state = state;
    trace.position = position;
    if (now < trace.next_radio && last.station == radio.station && last.track == radio.track &&
        same_state && last.match == radio.match && last.address == radio.address &&
        last.recent == radio.recent && last.candidate == radio.candidate && last.vehicle == radio.vehicle &&
        last.entity == radio.entity && last.on == radio.on && last.started == radio.started &&
        last.equipped == radio.equipped && last.law == radio.law &&
        last.retuning == radio.retuning && !rewound &&
        last.search == radio.search && last.receiver.selected == radio.receiver.selected &&
        last.receiver.powered == radio.receiver.powered && last.receiver.low == radio.receiver.low &&
        last.receiver.high == radio.receiver.high && last.player_station == radio.player_station)
        return;
    trace.next_radio = now + 1000;
    uint32_t duration = radio.length > 0 ? (uint32_t)(radio.length * 1000 + 0.5f) : 0;
    trace_write("radio t=%llu station=%08x track=%08x vehicle=%d power=%d entity=%08x started=%d retuning=%d "
                "posMs=%d lengthMs=%u song=%08x recent=%08x source=%08x candidate=%08x address=%08x state=%s program=%s "
                "playerStation=%08x search=%d enumerated=%d objects=%u powered=%u receiver=%d model=%016llx "
                "meters=%.2f radius=%u stationNear=%08x tuned=%08x volume=%.3f equipped=%d law=%d",
                now, radio.station, radio.track, radio.vehicle, radio.on, radio.entity, radio.started, radio.retuning,
                position, duration, radio.song, radio.recent, radio.source, radio.candidate, radio.address,
                states[state], state == NO_PROGRAM || radio.candidate != UINT32_MAX ? matches[radio.match] : "unused",
                radio.player_station, radio.search, radio.receiver.enumerated, radio.receiver.scanned,
                radio.receiver.powered, radio.receiver.selected, radio.receiver.model, radio.receiver.distance,
                radio.radius, radio.receiver.station, radio.receiver.tuned, radio.receiver.loudness,
                radio.equipped, radio.law);
}

void trace_decision(const Request *request, enum Category kind, uint64_t now, const char *reason)
{
    static const struct { const char *key; const wchar_t *label; } reasons[] = {
        {"loaded", L"已匹配，等待通道"}, {"bound", L"已绑定，等待播放"}, {"linked", L"已关联，等待进度"},
        {"playing", L"播放已确认"}, {"estimated", L"按时间估算"}, {"no-incident", L"无警情，已过滤"},
        {"field-speech", L"人物已匹配，跳过重复字幕"}, {"officer-channel", L"通道补显，来源待核实"},
        {"tag-radio", L"警员无线电标签，等待播放"}, {"context-radio", L"警员通话语境，等待播放"},
        {"waiting-mix", L"进度推进，等待混音输出"}, {"mixed-output", L"调度通道已输出，保留通话"},
        {"incident-end", L"警情刚结束，保留收尾通话"},
        {"rescan", L"通道已变化，重新查找"},
        {"not-played", L"未确认播放，已超时"}, {"disabled", L"已关闭此类字幕"}, {"capacity", L"候选队列已满"},
        {"timeout", L"进度超时"}, {"unlinked", L"未关联通道"}, {"detached", L"通道断开"},
        {"rewound", L"进度回退"}, {"finished", L"播放结束"}, {"caption-end", L"字幕结束"},
        {"displaced", L"三行已满，已让位"}, {"superseded", L"已被新片段替换"},
        {"single-lookup", L"只有一次查询"}, {"decode-error", L"字幕读取失败"}
    };
    const wchar_t *status = L"未确认播放";
    for (unsigned index = 0; index < sizeof reasons / sizeof *reasons; ++index)
        if (!strcmp(reason, reasons[index].key))
            status = reasons[index].label;
    trace.dispatch = (Activity){now, request->stream, categories[kind], status};
    trace_write("decision t=%llu stream=%08x address=%08x kind=%u channel=%u reason=%s",
                now, request->stream, request->address, kind, request->channel, reason);
}

static void observe(const Observation *sample, uint32_t position, const char *stage)
{
    static const char *const results[] = {"hit", "empty-slot", "unknown-bank", "slot-mismatch",
                                          "unknown-stem", "other-format", "unreadable"};
    static const wchar_t *const labels[] = {L"字幕命中", L"库中无字幕", L"音频包未收录", L"槽位不符",
                                            L"节目表未命中", L"其他格式", L"无法读取"};
    const Request *request = &sample->request;
    bool advanced = !strcmp(stage, "advanced") || !strcmp(stage, "progress");
    bool data = !strcmp(stage, "data");
    bool noise = sample->match == UNKNOWN_FORMAT || sample->match == UNREADABLE || sample->match == UNKNOWN_BANK;
    trace.samples += !strcmp(stage, "sample");
    trace.advanced += !strcmp(stage, "advanced");
    trace.misses += data && sample->match != INDEXED;
    if (noise && ++trace.noise > NOISE_LIMIT) {
        ++trace.skipped;
        return;
    }
    if (data || advanced) {
        Activity activity = {trace.now, request->stream, categories[sample->kind], labels[sample->match]};
        if (sample->kind == RADIO) {
            if (sample->match == UNKNOWN_STEM)
                activity.label = L"媒体流";
            if (sample->match == INDEXED)
                activity.status = advanced ? L"通道推进，字幕命中" : L"资源命中，待确认播放";
            trace.media = activity;
        }
        if (!noise || !trace.recent.status || trace.now - trace.recent.time > 2000)
            trace.recent = activity;
    }
    trace_write("audio t=%llu stage=%s stream=%08x offset=%llx index=%u flags=%08x entries=%u sig=%08x "
                "bank=%u channel=%u posMs=%u match=%s address=%08x kind=%u query=%08x site=%08x fmt=%08x levels=%08x",
                trace.now, stage, request->stream, request->offset, request->index, sample->flags,
                sample->entries, sample->signature, request->bank, request->channel, position,
                results[sample->match], request->address, sample->kind, request->query_hash, sample->site,
                sample->format, sample->levels);
}

static void trace_speech(const SpeechEvent *event)
{
    const Request *request = &event->request;
    const char *route = event->site == 0x02a9bdd6 ? "speech" : event->site == 0x043d26f5 ? "named" :
                        event->site == 0x043d27e8 ? "resolved" : event->site == 0x043d2834 ? "parent" : "unknown";
    uint32_t candidate = event->selected ? audio_candidate(event->partial, event->take) : 0;
    trace_write("voice t=%llu stage=%s serial=%08x site=%08x route=%s voice=%08x partial=%08x context=%08x "
                "sourceVoice=%08x sourcePartial=%08x take=%u candidate=%08x stream=%08x query=%08x bank=%u index=%u channel=%u "
                "verified=%d "
                "offset=%llx address=%08x type=%u flags=%08x parentType=%u parentFlags=%08x group=%u",
                trace.now, event->selected ? "select" : "bind", event->serial, event->site,
                event->selected ? route : "channel", event->voice, event->partial, audio_context(event->partial),
                event->source_voice, event->source_partial, event->take, candidate, request->stream, request->query_hash,
                request->bank, request->index, request->channel, event->verified, request->offset,
                event->selected ? UINT32_MAX : request->address,
                event->type, event->flags, event->parent_type, event->parent_flags, event->group);
    if (!event->selected) {
        if (request->channel < CHANNEL_LIMIT)
            trace.voices[request->channel].valid = false;
        trace.recent = (Activity){trace.now, request->stream, L"游戏语音",
                       !event->verified ? L"绑定信息不完整" :
                       request->address == UINT32_MAX ? L"已绑定，字幕未命中" : L"已绑定，等待进度"};
    }
}

static void trace_mix(const SpeechMix *mix)
{
    MixState *state = trace.voices + mix->channel;
    const SpeechMix *last = &state->mix;
    bool changed = !state->valid || last->bank != mix->bank || last->index != mix->index ||
                   last->voice != mix->voice || last->partial != mix->partial || mix->position < last->position;
    bool started = mix->position && !last->position;
    state->mix = *mix;
    state->seen = trace.now;
    if (!changed && !started && trace.now - state->reported < 400)
        return;
    Request request = {.stage = BOUND, .bank = mix->bank, .index = mix->index, .channel = mix->channel};
    CursorSample cursor = {0};
    enum CursorState status = audio_cursor(&request, &cursor);
    static const char *const states[] = {"idle", "running", "finished", "detached"};
    trace_write("mix t=%llu channel=%u bank=%u index=%u voice=%08x partial=%08x context=%08x speechMs=%u state=%s posMs=%u "
                "fmt=%08x lpHz=%u hpHz=%u lpQ=%u hpQ=%u sourceLp=%u sourceHp=%u sends=%04x,%04x,%04x,%04x "
                "routing=%08x modes=%08x",
                trace.now, mix->channel, mix->bank, mix->index, mix->voice, mix->partial, audio_context(mix->partial),
                mix->position, states[status], cursor.position, cursor.format, mix->low_pass, mix->high_pass,
                mix->low_q, mix->high_q, mix->source_low, mix->source_high, mix->sends[0], mix->sends[1],
                mix->sends[2], mix->sends[3], mix->routing, mix->modes);
    state->reported = trace.now;
    state->valid = true;
}

void trace_audio(uint64_t now, const Observations *samples, unsigned lost)
{
    trace.now = now;
    if (now >= trace.next_noise) {
        trace.next_noise = now + 1000;
        trace.noise = 0;
    }
    if (lost || samples->dropped) {
        trace.lost += lost + samples->dropped;
        trace_write("loss t=%llu queue=%u trace=%u", now, lost, samples->dropped);
    }
    for (unsigned index = 0; index < samples->count; ++index) {
        const Observation *sample = samples->items + index;
        observe(sample, 0, sample->request.stage == LOOKUP ? "lookup" : "data");
    }
    for (unsigned index = 0; index < samples->speech_count; ++index)
        trace_speech(samples->speech + index);
    for (unsigned index = 0; index < samples->mix_count; ++index)
        trace_mix(samples->mix + index);
    if (now >= trace.next_scan) {
        trace.next_scan = now + 100;
        trace.pool = audio_monitor(now, observe);
    }
}

static void cue_state(unsigned slot, const Recording *recording, uint32_t position, bool visible, bool held)
{
    int index = recording ? recording_index(recording, position) : -1;
    const Cue *cue = index >= 0 ? recording->cues + index : NULL;
    if (cue && position >= cue->end && recording->kind != MUSIC)
        cue = NULL;
    CueState state = {recording ? recording->address : UINT32_MAX, cue ? index : -1, visible, held};
    CueState last = trace.cues[slot];
    if (last.address == state.address && last.cue == state.cue && last.visible == state.visible && last.held == held)
        return;
    trace.cues[slot] = state;
    trace_write("cue t=%llu lane=%s%u address=%08x posMs=%u cue=%d count=%u start=%u end=%u zh=%u original=%u state=%s",
                trace.now, slot == DISPATCH_ROWS ? "media" : "dispatch", slot == DISPATCH_ROWS ? 0 : slot,
                state.address, position, state.cue, recording ? recording->count : 0, cue ? cue->start : 0,
                cue ? cue->end : 0, cue ? cue->zh_size : 0, cue ? cue->original_size : 0,
                !recording ? "idle" : !cue ? "gap" : !visible ? "hidden" : held ? "held" : "ready");
}

static const wchar_t *radio_status(void)
{
    static const wchar_t *const states[] = {
        L"玩家状态不可用", L"车辆无可用电台", L"未收到玩家电台", L"电台未开始播放", L"切台中", L"无曲目编号",
        L"下车后忽略原车进度", L"车载电台已关", L"车辆电台不一致", L"无播放进度", L"等待收音机进度推进",
        L"无节目时长", L"进度超过节目时长", L"节目未匹配", L"等待二次确认", L"字幕读取失败",
        L"歌曲命中", L"节目资源与进度命中", L"播客时长命中", L"电台与时长命中"
    };
    static const wchar_t *const matches[] = {L"节目未匹配", L"曲目和时长均未命中", L"仅其他台时长相符",
                                             L"缺少对应音频资源", L"多个节目时长相同", L"播客条件不符"};
    if (trace.radio_state == NO_RECEIVER && trace.radio.law)
        return L"执法车辆，已忽略娱乐电台";
    return trace.radio_state == NO_PROGRAM ? matches[trace.radio.match] : states[trace.radio_state];
}

static void activity_row(wchar_t *row, Activity activity)
{
    if (!activity.status) {
        swprintf(row, TRACE_CHARS, L"暂无记录");
        return;
    }
    uint64_t age = trace.now - activity.time;
    swprintf(row, TRACE_CHARS, L"%ls  %08X   %ls   ·   %llu 秒前",
             activity.label, activity.stream, activity.status, age / 1000);
}

static void update_view(const Signals *signals, bool visible, unsigned pending, unsigned dispatch)
{
    TraceView *view = &trace.panel;
    view->enabled = true;
    view->visible = !trace.hidden;
    view->warning = !trace.file || trace.full;
    if (trace.hidden)
        return;
    uint64_t seconds = trace.now / 1000;
    swprintf(view->rows[0], TRACE_CHARS, L"音频诊断    %02llu:%02llu     %ls     标记 %u     丢包 %u",
             seconds / 60, seconds % 60, !trace.file ? L"日志写入失败" : trace.full ? L"日志已满" : L"正在记录",
             trace.marks, trace.lost);
    RadioTrace radio = trace.radio;
    if (radio.receiver.selected)
        swprintf(view->rows[1], TRACE_CHARS, L"收音机 %.1f 米    电台 %08X    曲目 %08X",
                 radio.receiver.distance, radio.station, radio.track);
    else if (radio.search && radio.receiver.powered)
        swprintf(view->rows[1], TRACE_CHARS, L"收音机 %.1f 米    %ls    范围 %u 米", radio.receiver.distance,
                 radio.receiver.distance > radio.radius ? L"超出范围" : L"台号不可用", radio.radius);
    else if (radio.search)
        swprintf(view->rows[1], TRACE_CHARS, L"车外    %u 米内未找到开机收音机    物件 %u",
                 radio.radius, radio.receiver.scanned);
    else
        swprintf(view->rows[1], TRACE_CHARS, L"%ls    电台 %08X    曲目 %08X",
                 radio.vehicle ? L"车内" : L"车外", radio.station, radio.track);
    unsigned media = (1u << PROGRAM) | (1u << ACTIVE);
    const wchar_t *state = !visible ? L"字幕总开关已关" : trace.radio_state < SONG_MATCH ? L"" :
        trace.paint.disabled & media ? L"频道已关" : trace.paint.painted & media ? L"已绘制" :
        trace.paint.expected & media ? L"未绘制" : L"当前无字幕行";
    if (trace.position >= 0)
        swprintf(view->rows[2], TRACE_CHARS, L"%ls    %.1f 秒    %ls", radio_status(), trace.position / 1000.0, state);
    else
        swprintf(view->rows[2], TRACE_CHARS, L"%ls    %ls", radio_status(), state);
    activity_row(view->rows[3], trace.media);
    swprintf(view->rows[4], TRACE_CHARS, L"%ls   候选 %u   待确认 %u   已绘制 %u/3   %ls",
             trace.incident ? L"有警情" : L"无警情", signals->count, pending, dispatch,
             trace.pool ? L"通道可读" : L"通道不可读");
    activity_row(view->rows[5], trace.dispatch);
    activity_row(view->rows[6], trace.recent);
    swprintf(view->rows[7], TRACE_CHARS, L"Ctrl+Alt+M  标记当前声音       Ctrl+Alt+D  隐藏面板");
}

void trace_frame(TraceView *view, const Signals *signals, const Playback *player, const Frame *live,
                 bool incident, bool visible, bool editing, PaintTrace paint)
{
    uint64_t now = player->now;
    if (trace.paint.expected != paint.expected || trace.paint.painted != paint.painted ||
        trace.paint.disabled != paint.disabled)
        trace_write("hud t=%llu frame=%llu expected=%03x drawn=%03x disabled=%03x missed=%03x",
                    now, paint.time, paint.expected, paint.painted, paint.disabled,
                    paint.expected & ~(paint.painted | paint.disabled));
    trace.paint = paint;
    unsigned dispatch = 0, pending = 0, retained = 0;
    for (unsigned slot = 0; slot < DISPATCH_ROWS; ++slot) {
        const DispatchVoice *voice = player->dispatch + slot;
        bool held = !voice->sample.id && live->dispatch_ids[slot];
        retained += held;
        cue_state(slot, voice->sample.id || held ? &voice->recording : NULL,
                  held ? voice->previous.position : voice->sample.position, live->lines[DISPATCH + slot].alpha > 0, held);
        dispatch += (paint.painted >> (DISPATCH + slot)) & 1;
    }
    uint64_t elapsed = now - player->sampled;
    uint32_t position = player->position + (player->track.kind == MUSIC && elapsed <= 120 ? (uint32_t)elapsed : 0);
    cue_state(DISPATCH_ROWS, player->track.count ? &player->track : NULL, position,
              live->lines[ACTIVE].alpha > 0 || live->lines[PROGRAM].alpha > 0, false);
    for (unsigned index = 0; index < signals->count; ++index)
        pending += !signals->dispatch[index].shown;
    if (now >= trace.next_stats || incident != trace.incident) {
        trace.next_stats = now + 2000;
        trace.incident = incident;
        trace_write("stats t=%llu incident=%d pool=%d pending=%u playingRows=%u visible=%d editing=%d "
                    "channels=%u advanced=%u dataMiss=%u lost=%u noiseSkipped=%u heldRows=%u",
                    now, incident, trace.pool, pending, dispatch, visible, editing, trace.samples,
                    trace.advanced, trace.misses, trace.lost, trace.skipped, retained);
    }
    if (now >= trace.next_view) {
        trace.next_view = now + 200;
        update_view(signals, visible, pending, dispatch);
    }
    *view = trace.panel;
    if (GetTickCount64() >= trace.next_flush) {
        trace.next_flush = GetTickCount64() + 500;
        flush();
    }
}
