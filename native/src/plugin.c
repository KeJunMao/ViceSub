#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <stdarg.h>
#include <string.h>
#include "world.h"
#include "hud.h"
#include "profile.h"

_Static_assert(VISE_ABI_MAJOR == 1 && VISE_ABI_MINOR >= 11, "VISE ABI 1.11 or later required");

enum { RADIO_STALL_MS = 400, RADIO_SOURCE_MS = 800 };
enum DiagnosticMode { BASIC_LOG, REQUEST_LOG, AUDIO_TRACE };

static vise_host_api_v1 host;
static Catalog catalog;
static Playback player;
static Signals signals;
static Layout layout;
static Editor editor;
static void (VISE_CALL *capture_input)(int);
static void (VISE_CALL *menu_open)(int);
typedef struct {
    unsigned code, modifiers;
} KeyPress;
static SRWLOCK key_guard = SRWLOCK_INIT;
static KeyPress keys[32];
static unsigned queued;
static bool visible, require_incident;
static enum DiagnosticMode diagnostics;
static uint64_t next_track, next_stats, next_speech;
static uint32_t previous_timer;
static unsigned requests, matched, dropped, radius, radio_radius;
static wchar_t root[900], settings[1024];
static vise_handle_t tick_handle, hud_handle, key_handle;
static double ui_time;
static int previous_speakers = -2;
typedef struct {
    uint32_t last_station, last_track, last_address, pending, source;
    uint32_t last_player_station, last_player_track;
    float clock;
    uint64_t advanced;
    VehicleRadio previous;
    NearbyRadio previous_receiver;
    bool initialized, last_started, last_retuning, last_playing, left_vehicle;
} RadioState;
static RadioState radio_state;

static void reset_state(void)
{
    AcquireSRWLockExclusive(&key_guard);
    queued = 0;
    memset(keys, 0, sizeof keys);
    ReleaseSRWLockExclusive(&key_guard);
    memset(&player, 0, sizeof player);
    signals = (Signals){0};
    layout = (Layout){0};
    editor = (Editor){0};
    capture_input = NULL;
    menu_open = NULL;
    visible = require_incident = false;
    diagnostics = BASIC_LOG;
    next_track = next_stats = next_speech = 0;
    previous_timer = 0;
    requests = matched = dropped = radius = radio_radius = 0;
    tick_handle = hud_handle = key_handle = (vise_handle_t){0};
    ui_time = 0;
    previous_speakers = -2;
    radio_state = (RadioState){.last_address = UINT32_MAX, .pending = UINT32_MAX, .source = UINT32_MAX, .clock = -1};
    world_reset();
}

static void log_message(const char *format, ...)
{
    char text[512];
    va_list args;
    va_start(args, format);
    vsnprintf(text, sizeof text, format, args);
    va_end(args);
    host.log(host.ctx, VISE_LOG_INFO, (vise_str_view_t){text, strlen(text)});
    if (diagnostics == AUDIO_TRACE)
        trace_write("%s", text);
}

static unsigned option(const wchar_t *key, unsigned fallback, unsigned minimum, unsigned maximum)
{
    unsigned value = GetPrivateProfileIntW(L"Subtitles", key, fallback, settings);
    return value >= minimum && value <= maximum ? value : fallback;
}

static bool paths(wchar_t *data)
{
    DWORD size = GetModuleFileNameW(GetModuleHandleW(L"vise_core.dll"), root, 900);
    if (!size || size >= 900)
        return false;
    wchar_t *separator = wcsrchr(root, L'\\');
    if (!separator)
        return false;
    *separator = 0;
    swprintf(settings, 1024, L"%ls\\plugins\\ViceSubNative\\settings.ini", root);
    swprintf(data, 1024, L"%ls\\plugins\\ViceSubNative\\catalog.vsc", root);
    return true;
}

static uint32_t native(uint64_t hash, uint32_t arg, unsigned count)
{
    vise_native_ctx_v1 call = {.size = sizeof call, .arg_count = count, .args = {arg}};
    if (!host.invoke_native || host.invoke_native(host.ctx, hash, &call) != VISE_OK || !call.return_count)
        return 0;
    return (uint32_t)call.returns[0];
}

static float track_seconds(uint64_t hash, uint32_t station)
{
    vise_native_ctx_v1 call = {.size = sizeof call, .arg_count = 1, .args = {station}};
    if (host.invoke_native(host.ctx, hash, &call) != VISE_OK || !call.return_count)
        return -1;
    float seconds;
    memcpy(&seconds, call.returns, sizeof seconds);
    return seconds >= 0 && seconds < 86400 ? seconds : -1;
}

static bool radio_progressing(uint64_t now, float clock, bool reset)
{
    if (reset || radio_state.clock < 0 || clock < radio_state.clock)
        radio_state.advanced = 0;
    else if (clock > radio_state.clock)
        radio_state.advanced = now;
    radio_state.clock = clock;
    return radio_state.advanced && now - radio_state.advanced <= RADIO_STALL_MS;
}

static void sync_radio(void)
{
    VehicleRadio vehicle;
    bool valid = world_radio(&host, &vehicle);
    bool driving = vehicle.low || vehicle.high;
    bool unavailable = driving && (vehicle.equipped == 0 || vehicle.law);
    bool switched = vehicle.low != radio_state.previous.low || vehicle.high != radio_state.previous.high;
    uint32_t station = native(0x0329d4db2fc4c2d5ULL, 0, 0);
    bool tuned = station && station != 0x077e9145;
    bool started = tuned && native(0x53342055dcf38688ULL, 0, 1) == 1;
    bool retuning = tuned && native(0xb5deb19a5eae58c6ULL, 0, 0);
    uint32_t track = tuned ? native(0x82c12348be8ef532ULL, station, 1) : 0;
    if (driving || station != radio_state.last_player_station || track != radio_state.last_player_track || !started)
        radio_state.left_vehicle = false;
    else if (switched)
        radio_state.left_vehicle = true;
    radio_state.last_player_station = station;
    radio_state.last_player_track = track;
    bool search = valid && !driving && !retuning && (!started || radio_state.left_vehicle);
    NearbyRadio receiver = world_nearby_radio(&host, player.now, search ? radio_radius : 0,
                                             diagnostics == AUDIO_TRACE ? trace_write : NULL);
    if (receiver.selected) {
        station = receiver.station;
        track = native(0x82c12348be8ef532ULL, station, 1);
        started = tuned = true;
    }
    switched |= receiver.selected != radio_state.previous_receiver.selected ||
                (receiver.selected && (receiver.low != radio_state.previous_receiver.low || receiver.high != radio_state.previous_receiver.high));
    bool changed = station != radio_state.last_station || track != radio_state.last_track;
    bool playing = valid && !unavailable && started && !retuning && track && (!radio_state.left_vehicle || receiver.selected) &&
                   (!driving || (vehicle.on && vehicle.station == station));
    bool inspect_track = diagnostics == AUDIO_TRACE && track;
    float clock = playing || inspect_track ? track_seconds(0x9f04fc8ddb7dc4caULL, station) : -1;
    bool progressing = radio_progressing(player.now, playing ? clock : -1, switched || changed);
    bool waiting = receiver.selected && playing && clock >= 0 && !progressing;
    playing = playing && clock >= 0 && !waiting;
    float seconds = playing ? clock : -1;
    bool recent_source = player.now - signals.radio_time <= RADIO_SOURCE_MS;
    if (switched || changed || !playing || !radio_state.last_playing) {
        radio_state.pending = radio_state.source = UINT32_MAX;
        if ((!receiver.selected && (switched || !playing)) || !recent_source)
            signals.radio_source = UINT32_MAX;
    }
    uint32_t song = playing || inspect_track ? catalog_track(&catalog, track) : UINT32_MAX;
    uint32_t address = playing ? song : UINT32_MAX;
    uint32_t duration = 0;
    float length = -1;
    enum ProgramMatch match = PROGRAM_OK;
    const Program *program = NULL;
    if (playing && address == UINT32_MAX) {
        length = track_seconds(0xbd161dcea2827a85ULL, station);
        if (length > 0 && seconds <= length) {
            duration = (uint32_t)(length * 1000 + 0.5f);
            if (recent_source && signals.radio_source != UINT32_MAX) {
                const Program *candidate = catalog_program(&catalog, station, duration, signals.radio_source);
                if (candidate && candidate->address == signals.radio_source)
                    radio_state.source = signals.radio_source;
            }
            program = catalog_resolve(&catalog, station, duration, radio_state.source, &match);
            if (program && radio_state.pending == program->address)
                address = program->address;
        }
    }
    radio_state.pending = program ? program->address : UINT32_MAX;
    playback_track(&player, &catalog, address, seconds >= 0 ? (uint32_t)(seconds * 1000) : 0);
    if (diagnostics == AUDIO_TRACE) {
        trace_radio(player.now, (RadioTrace){
            .match = match, .station = station, .track = track, .entity = vehicle.station,
            .clock = clock, .length = length, .song = song, .source = radio_state.source,
            .recent = signals.radio_source, .candidate = radio_state.pending, .address = address,
            .vehicle = driving, .on = vehicle.on, .equipped = vehicle.equipped, .law = vehicle.law,
            .started = started, .retuning = retuning, .receiver = receiver, .search = search && radio_radius,
            .radius = radio_radius, .player_station = radio_state.last_player_station,
            .valid = valid, .unavailable = unavailable, .tuned = tuned, .left_vehicle = radio_state.left_vehicle,
            .waiting = waiting, .decoded = player.track.count != 0, .podcast = program && program->mode == PODCAST
        });
    }
    if (!radio_state.initialized || switched || changed || radio_state.last_address != address || playing != radio_state.last_playing ||
        vehicle.on != radio_state.previous.on || vehicle.station != radio_state.previous.station ||
        vehicle.equipped != radio_state.previous.equipped || vehicle.law != radio_state.previous.law ||
        radio_state.last_started != started || radio_state.last_retuning != retuning)
        log_message("[ViceSubNative] media t=%llu station=%08x track=%08x vehicle=%d on=%d entityStation=%08x "
                    "started=%d retuning=%d seconds=%.3f durationMs=%u stream=%08x nearby=%d meters=%.2f "
                    "equipped=%d law=%d result=%s",
                    player.now, station, track, driving, vehicle.on, vehicle.station, started, retuning,
                    seconds, duration, program ? program->stream : 0, receiver.selected, receiver.distance,
                    vehicle.equipped, vehicle.law, unavailable ? "no-receiver" : retuning ? "retuning" : !playing ? "off" :
                    !player.track.count ? (program ? "checking" : "unmapped") :
                    player.track.kind == MUSIC ? "song" : radio_state.source == address ? "resource+clock" :
                    program && program->mode == PODCAST ? "podcast-duration" : "station+duration");
    radio_state.initialized = true;
    radio_state.previous = vehicle;
    radio_state.previous_receiver = receiver;
    radio_state.last_started = started;
    radio_state.last_retuning = retuning;
    radio_state.last_playing = playing;
    radio_state.last_station = station;
    radio_state.last_track = track;
    radio_state.last_address = address;
}

static void VISE_CALL key(void *user, uint32_t code, int32_t down, uint32_t modifiers)
{
    (void)user;
    if (!down || ((modifiers & VISE_KEY_MOD_REPEAT) && (code < VK_LEFT || code > VK_DOWN)))
        return;
    if (!(code >= VK_LEFT && code <= VK_DOWN) && !(code >= '1' && code <= '4') &&
        code != VK_RETURN && code != VK_ESCAPE &&
        code != VK_OEM_PLUS && code != VK_OEM_MINUS && code != 'E' && code != 'Z' && code != 'Y' &&
        !(diagnostics == AUDIO_TRACE && (code == 'M' || code == 'D') && modifiers == (VISE_KEY_MOD_CTRL | VISE_KEY_MOD_ALT)))
        return;
    AcquireSRWLockExclusive(&key_guard);
    if (queued < 32)
        keys[queued++] = (KeyPress){code, modifiers & ~VISE_KEY_MOD_REPEAT};
    ReleaseSRWLockExclusive(&key_guard);
}

static void finish_edit(int command)
{
    if (command == KEEP_EDITING)
        return;
    if (command == COMMIT_EDIT) {
        if (!layout_save(&editor.draft, settings)) {
            editor.view.failed = true;
            log_message("[ViceSubNative] Cannot save settings.ini");
            return;
        }
        layout = editor.draft;
        visible = true;
    }
    editor.view.open = false;
    if (capture_input)
        capture_input(0);
    if (menu_open)
        menu_open(0);
    log_message("[ViceSubNative] editor %s", command == COMMIT_EDIT ? "saved" : "cancelled");
}

static HWND game_window(void)
{
    HWND window = GetForegroundWindow();
    DWORD process = 0;
    GetWindowThreadProcessId(window, &process);
    return process == GetCurrentProcessId() ? window : NULL;
}

static void input(const Frame *live)
{
    KeyPress batch[32];
    AcquireSRWLockExclusive(&key_guard);
    unsigned length = queued;
    memcpy(batch, keys, length * sizeof *keys);
    queued = 0;
    ReleaseSRWLockExclusive(&key_guard);
    if (editor.view.open && !game_window()) {
        finish_edit(DISCARD_EDIT);
        return;
    }
    for (unsigned index = 0; index < length; ++index) {
        unsigned code = batch[index].code, modifiers = batch[index].modifiers;
        if ((code == 'M' || code == 'D') && game_window()) {
            trace_input(code, &player, live);
            continue;
        }
        bool toggle = code == 'E' && modifiers == (VISE_KEY_MOD_CTRL | VISE_KEY_MOD_ALT);
        if (editor.view.open) {
            int action = toggle ? COMMIT_EDIT : editor_key(&editor, code, modifiers == VISE_KEY_MOD_CTRL);
            finish_edit(action);
        } else if (toggle && game_window()) {
            int32_t busy = 0;
            if (host.is_menu_open && host.is_menu_open(host.ctx, &busy) == VISE_OK && busy)
                continue;
            editor_begin(&editor, &layout, live);
            editor.pressed = (GetAsyncKeyState(VK_LBUTTON) & 0x8000) != 0;
            if (capture_input)
                capture_input(1);
            if (menu_open)
                menu_open(1);
            log_message("[ViceSubNative] editor opened");
        }
    }
    if (!editor.view.open)
        return;
    HWND window = game_window();
    POINT point;
    RECT client;
    if (!window || !GetClientRect(window, &client) || !client.right || !client.bottom) {
        finish_edit(DISCARD_EDIT);
        return;
    }
    CURSORINFO cursor = {.cbSize = sizeof cursor};
    editor.view.cursor = !GetCursorInfo(&cursor) || !(cursor.flags & CURSOR_SHOWING);
    if (GetCursorPos(&point) && ScreenToClient(window, &point)) {
        Geometry geometry = hud_geometry();
        finish_edit(editor_pointer(&editor, &geometry, point.x * geometry.width / client.right,
            point.y * geometry.height / client.bottom, (GetAsyncKeyState(VK_LBUTTON) & 0x8000) != 0));
    }
}

static void VISE_CALL tick(void *user, double seconds)
{
    (void)user;
    if (seconds > 0 && seconds < 30)
        ui_time += seconds * 1000;
    uint32_t timer = native(0x582c0998b0981713ULL, 0, 0);
    uint32_t delta = timer - previous_timer;
    if (timer && previous_timer && delta < 30000)
        player.now += delta;
    else if (seconds > 0 && seconds < 30)
        player.now += (uint32_t)(seconds * 1000 + 0.5);
    previous_timer = timer;
    Request batch[REQUEST_LIMIT];
    static Observations samples;
    unsigned lost;
    unsigned length = audio_drain(batch, &lost, diagnostics == AUDIO_TRACE ? &samples : NULL);
    dropped += lost;
    if (diagnostics == AUDIO_TRACE)
        trace_audio(player.now, &samples, lost);
    for (unsigned pos = 0; pos < length; ++pos) {
        Request event = batch[pos];
        if (event.stage == DATA || event.stage == PROGRAM_DATA) {
            ++requests;
            matched += event.address != UINT32_MAX;
        }
        signals_receive(&signals, &catalog, event, player.now, log_message);
        if (diagnostics == REQUEST_LOG)
            log_message("[ViceSubNative] data t=%llu stage=%u asset=audio_%llx_%08x index=%u address=%08x",
                        player.now, event.stage, event.offset, event.stream, event.index, event.address);
    }
    static bool observed_incident;
    if (signals.count || player.now >= next_track)
        observed_incident = world_incident(&host);
    if (player.now >= next_speech && (player.enabled & ((1u << NPC) | (1u << OFFICER)))) {
        next_speech = player.now + 80;
        world_sample(&host, &player, &catalog, radius, &signals, observed_incident,
                     log_message, diagnostics == AUDIO_TRACE ? trace_write : NULL);
    }
    signals_dispatch(&signals, &player, &catalog, observed_incident, audio_cursor, log_message);
    if (player.now >= next_track && (player.enabled & ((1u << MUSIC) | (1u << RADIO)))) {
        next_track = player.now + 90;
        sync_radio();
    }
    if (player.now >= next_stats) {
        next_stats = player.now + 15000;
        AudioStats stats = audio_stats();
        log_message("[ViceSubNative] totals data=%u indexed=%u dropped=%u bindCalls=%u succeeded=%u "
                    "located=%u bindIndexed=%u bound=%u searches=%u linked=%u unavailable=%u ambiguous=%u "
                    "estimated=%u playing=%u expired=%u speechCalls=%u speechBound=%u",
                    requests, matched, dropped, stats.calls, stats.succeeded, stats.located, stats.indexed,
                    stats.bound, stats.searches, stats.linked, stats.unavailable, stats.ambiguous,
                    signals.estimates, signals.plays, signals.expired, stats.speech_calls, stats.speech_bound);
    }
    Frame live = playback_frame(&player, BILINGUAL);
    input(&live);
    int speakers = profile_speakers();
    if (previous_speakers != speakers) {
        log_message("[ViceSubNative] profile subtitlesSpeaker=%s",
                    speakers < 0 ? "unknown" : speakers ? "true" : "false");
        previous_speakers = speakers;
    }
    Scene scene = {.layout = layout, .show_speakers = speakers == 1, .time_ms = (uint64_t)(ui_time + 0.5)};
    if (editor.view.open) {
        scene.layout = editor.draft;
        scene.edit = editor.view;
        scene.frame = editor.frozen;
    } else if (visible) {
        scene.animate_dispatch = !signals.count || observed_incident || player.call_count;
        for (unsigned slot = 0; slot < DISPATCH_ROWS; ++slot)
            scene.animate_dispatch |= live.dispatch_ids[slot] != 0;
        scene.frame = live;
        if (!player.dual)
            scene.frame.lines[SECONDARY].alpha = 0;
    }
    if (diagnostics == AUDIO_TRACE)
        trace_frame(&scene.trace, &signals, &player, &live, observed_incident, visible, editor.view.open, hud_paint_trace());
    hud_publish(&scene);
}

VISE_PLUGIN_ENTRY(const vise_host_api_v1 *api, vise_plugin_info_v1 *info)
{
    if (!vise_host_compatible(api) || !info || !api->log || !api->invoke_native ||
        !api->register_tick || !api->unregister_tick || !api->register_hud || !api->unregister_hud ||
        !api->register_key || !api->unregister_key)
        return VISE_ERR_ABI_MISMATCH;
    *info = (vise_plugin_info_v1){sizeof *info, VISE_ABI_MAJOR, VISE_ABI_MINOR,
        {"ViceSub Native", 14}, {VSN_VERSION, sizeof VSN_VERSION - 1}, {"ViceSub Native contributors", 27}};
    reset_state();
    host = *api;
    host.size = sizeof host;
    wchar_t data[1024];
    if (!paths(data) || !catalog_open(&catalog, data)) {
        log_message("[ViceSubNative] Cannot open plugins/ViceSubNative/catalog.vsc");
        return VISE_ERR_NOT_FOUND;
    }
    visible = option(L"Enabled", 1, 0, 1);
    layout_read(&layout, settings);
    HMODULE core = GetModuleHandleW(L"vise_core.dll");
    if (core) {
        capture_input = (void (VISE_CALL *)(int))(void *)GetProcAddress(core, "vise_core_set_input_capture");
        menu_open = (void (VISE_CALL *)(int))(void *)GetProcAddress(core, "vise_core_set_menu_open");
    }
    diagnostics = option(L"Diagnostics", BASIC_LOG, BASIC_LOG, AUDIO_TRACE);
    radius = option(L"DialogueMeters", 12, 1, 30);
    radio_radius = option(L"RadioMeters", 12, 0, 30);
    require_incident = option(L"RequireIncident", 1, 0, 1);
    signals.allow_unflagged = !require_incident;
    signals.radio_source = UINT32_MAX;
    signals.find_channels = audio_find;
    player.delay = option(L"DelayMs", 0, 0, 3000);
    player.dispatch_hold = option(L"DispatchHoldMs", 3500, 0, 10000);
    player.dual = option(L"DualVoices", 1, 0, 1);
    const wchar_t *sources[] = {L"Ambient", L"Officers", L"Central", L"Air", L"Air", L"Officers"};
    player.enabled = (1u << MUSIC) | (1u << RADIO);
    for (unsigned pos = 0; pos < RADIO; ++pos)
        player.enabled |= option(sources[pos], 1, 0, 1) << pos;
    Style style = {.backdrop = option(L"Backdrop", 0, 0, 95) / 100.0f};
    if (!hud_init(style)) {
        log_message("[ViceSubNative] VISE canvas bridge unavailable");
        catalog_close(&catalog);
        reset_state();
        return VISE_ERR_NOT_SUPPORTED;
    }
    if (diagnostics == AUDIO_TRACE) {
        signals.decision = trace_decision;
        bool opened = trace_open(root);
        log_message("[ViceSubNative] audio-trace file=%s enabled=%u categories=%02x delayMs=%u "
                    "dispatch=%d radio=%d lyrics=%d dispatchHoldMs=%u", opened ? "open" : "failed", (unsigned)visible, player.enabled,
                    player.delay, layout.channels[DISPATCHES].enabled, layout.channels[BROADCAST].enabled,
                    layout.channels[SONG].enabled, player.dispatch_hold);
    }
    vise_status_t status = api->register_hud(api->ctx, hud_draw, NULL, &hud_handle);
    if (status == VISE_OK)
        status = api->register_tick(api->ctx, tick, NULL, &tick_handle);
    if (status == VISE_OK)
        status = api->register_key(api->ctx, key, NULL, &key_handle);
    if (status == VISE_OK)
        status = audio_start(api, &catalog, diagnostics == AUDIO_TRACE);
    if (status != VISE_OK) {
        if (api->unregister_key && vise_handle_valid(key_handle))
            api->unregister_key(api->ctx, key_handle);
        if (api->unregister_tick && vise_handle_valid(tick_handle))
            api->unregister_tick(api->ctx, tick_handle);
        if (api->unregister_hud && vise_handle_valid(hud_handle))
            api->unregister_hud(api->ctx, hud_handle);
        log_message("[ViceSubNative] Registration failed (%d), check game build and conflicting plugins", status);
        trace_close();
        hud_close();
        catalog_close(&catalog);
        reset_state();
        return status;
    }
    if (diagnostics == AUDIO_TRACE) {
        AudioStats stats = audio_stats();
        trace_write("observers speechBinding=%d speechSelection=%d radioMeters=%u requireIncident=%d speechMix=%d",
                    stats.binding_enabled, stats.selection_enabled, radio_radius, require_incident, stats.mix_enabled);
    }
    profile_watch(root);
    log_message("[ViceSubNative] ready version=" VSN_VERSION " banks=%u tracks=%u programs=%u voices=%u radius=%u incident=%u viseAbi=%u.%u",
                catalog.bank_count, catalog.track_count, catalog.program_count, catalog.voice_count, radius,
                (unsigned)require_incident, (unsigned)api->abi_major, (unsigned)api->abi_minor);
    return VISE_OK;
}

VISE_PLUGIN_SHUTDOWN(const vise_host_api_v1 *api)
{
    const vise_host_api_v1 *host_api = api ? api : &host;
    if (host_api->unregister_key && vise_handle_valid(key_handle)) {
        host_api->unregister_key(host_api->ctx, key_handle);
        key_handle = (vise_handle_t){0};
    }
    if (host_api->unregister_tick && vise_handle_valid(tick_handle)) {
        host_api->unregister_tick(host_api->ctx, tick_handle);
        tick_handle = (vise_handle_t){0};
    }
    if (host_api->unregister_hud && vise_handle_valid(hud_handle)) {
        host_api->unregister_hud(host_api->ctx, hud_handle);
        hud_handle = (vise_handle_t){0};
    }
    if (editor.view.open)
        finish_edit(DISCARD_EDIT);
    profile_stop();
    audio_stop();
    trace_close();
    hud_close();
    catalog_close(&catalog);
    reset_state();
}
