#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <assert.h>
#include <math.h>
#include <stdarg.h>
#include <stdio.h>
#include <string.h>
#include "hud.h"
#include "profile.h"
#include "signals.h"

static Catalog catalog;
static Playback player;
static Recording recording;
static vise_tick_fn tick;
static vise_hud_fn hud;
static vise_key_fn key;
static int (*observe)(const void *, int, uint32_t);
static int (*locate)(const uint32_t *, const uint32_t *, uint32_t);
static uintptr_t (*current)(uintptr_t, uint32_t);
static int (*bind_wave)(const uint8_t *, const void *);
static int (*bind_speech)(const uint8_t *);
static bool (*select_speech)(const uint8_t *, uint32_t, uint32_t, uint32_t, uint32_t, uintptr_t, uintptr_t);
static bool (*update_speech)(const uint8_t *, uint32_t, const uint8_t *);
static unsigned speech_updates;
static const uint32_t speech_bank[] = {0x54414441, 0xff020001, 4, 88, 0x0a8ac5ee, 0x16c9de6a,
                                       0x1cf26ad1, 0x1ee1b464, 3, 4};
static float distance = 20, other_distance = 5, position, duration;
static uint32_t station, track, wanted, vehicle, entity_station;
static bool talking = true, other_talking, wrong_voice, radio_on, started, retuning, failed_time;
static bool third_talking, primary_is_officer;
static bool law_vehicle, no_receiver, equipment_unavailable;
static bool remote_officer, invalid_roster;
static uint32_t remote_partial = 0x3e590fc0, remote_context = 0x062029f1;
static unsigned roster_queries;
typedef struct {
    uint32_t station, tuned;
    float distance;
    bool powered;
} TestReceiver;
static TestReceiver receivers[3];
static bool script_thread, object_query_fails, test_models;
static unsigned open_sets, destroyed_sets, volume_queries;
static uint32_t requested_station;
static char radio_tag;
static unsigned officer_calls;
static uint32_t primary_take = 1, other_take = 2, primary_query;
static uint32_t primary_partial = 0x3e590fc0;
static SpeechDetails primary_details = {.tags = {0x12345678, 0xaabbccdd}, .tag_count = 2};
static char tags[2];
static bool officer_lanes[2];
static uint32_t audio_memory[(0x0a9246e8 - 0x09aeb630 + 8) / 4];
static uint8_t wave_objects[64][0x140];
static uint32_t *wave_cursor;
static bool skip_binding;
static unsigned estimated_lines, cursor_lines, linked_lines, dialogue_changes;
static uint32_t next_handle_id;
static unsigned unregistered_tick, unregistered_hud, unregistered_key, unregistered_hooks;
static void (*begin_frame)(int, int);
static void (*end_frame)(unsigned, const char *);
static float (*draw_opacity)(unsigned);
static int (*draw_left)(unsigned);
static int (*right_gap)(void);

static void output(void *ctx, vise_log_level_t level, vise_str_view_t message)
{
    assert(!ctx && level == VISE_LOG_INFO && message.len == strlen(message.data));
    estimated_lines += strstr(message.data, "result=estimated") != NULL;
    cursor_lines += strstr(message.data, "result=playing") != NULL;
    linked_lines += strstr(message.data, "result=linked") != NULL;
    if (strstr(message.data, "officer-radio t=")) {
        assert(sscanf(strstr(message.data, "tag="), "tag=%c", &radio_tag) == 1);
        ++officer_calls;
    }
    if (strstr(message.data, "dialogue t=")) {
        unsigned lane;
        assert(sscanf(strstr(message.data, "lane="), "lane=%u", &lane) == 1 && lane < 2);
        assert(sscanf(strstr(message.data, "tag="), "tag=%c", &tags[lane]) == 1);
        officer_lanes[lane] = strstr(message.data, "role=officer") != NULL;
        ++dialogue_changes;
    }
    puts(message.data);
}

static int original(const void *object, int index, uint32_t type)
{
    assert(object && index >= 0 && type);
    return 2;
}

static int lookup(const uint32_t *header, const uint32_t *entries, uint32_t hash)
{
    if (header == speech_bank && entries == speech_bank + 4) {
        assert((hash & STREAM_MASK) == speech_bank[5]);
        return 1;
    }
    assert(entries == header + 4 && (hash == 1 || hash == 2));
    return (int)hash - 1;
}

static int bind_original(const uint8_t *sound, const void *bank)
{
    const uint32_t *header = bank;
    uint32_t stream;
    memcpy(&stream, sound + 0x124, sizeof stream);
    assert(locate(header, header + 4, stream) == (int)stream - 1);
    return 1;
}

static int bind_speech_original(const uint8_t *sound)
{
    assert(sound && locate(speech_bank, speech_bank + 4, 0xb6c9de6a) == 1);
    return 1;
}

static bool select_speech_original(const uint8_t *sound, uint32_t voice, uint32_t alternate, uint32_t partial,
                                   uint32_t take, uintptr_t first, uintptr_t second)
{
    assert(sound && voice == 0x9a7458e0 && !alternate && partial == 0x3e590fc0 && take == 2 && !first && !second);
    return true;
}

static bool update_speech_original(const uint8_t *sound, uint32_t elapsed, const uint8_t *parameters)
{
    assert(sound && parameters && parameters[0x44] == 0x78);
    ++speech_updates;
    return elapsed == 17;
}

static void prepare_channel(const uint32_t *header)
{
    const uint16_t channel = 37, identity[] = {8, 0};
    static uint8_t banks[9][0x868], resource[0x38];
    uintptr_t base = (uintptr_t)banks, data = (uintptr_t)resource;
    memcpy(audio_memory + (0x0a9246e8 - 0x09aeb630) / 4, &base, sizeof base);
    memcpy(banks[8] + 8, &data, sizeof data);
    memcpy(resource + 0x30, &header, sizeof header);
    uint32_t *pool = audio_memory + (0x09af29f8 - 0x09aeb630) / 4;
    uintptr_t objects = (uintptr_t)wave_objects;
    memcpy(pool, &objects, sizeof objects);
    pool[2] = 64;
    pool[3] = sizeof wave_objects[0];
    memcpy(wave_objects[channel] + 0x68, identity, sizeof identity);
    audio_memory[channel / 32] = 1u << (channel % 32);
    wave_cursor = audio_memory + 0x23a8 / 4 + channel * 4;
    wave_cursor[1] = 0;
    wave_cursor[3] = (1u << 19) | (2u << 16) | 48000;
}

static void prepare_wave(const uint32_t *header)
{
    const uint16_t channel = 37, identity[] = {8, 0};
    const uint32_t stream = 1;
    uint8_t sound[0x138] = {0};
    memcpy(sound + 0x118, identity, sizeof identity);
    memcpy(sound + 0x124, &stream, sizeof stream);
    memcpy(sound + 0x12e, &channel, sizeof channel);
    prepare_channel(header);
    assert(bind_wave(sound, header) == 1);
}

static uintptr_t playing(uintptr_t pointer_to_component, uint32_t flags)
{
    static uint8_t object[0x2b0], data[0xa90];
    uint32_t component = *(const uint32_t *)pointer_to_component;
    uintptr_t pointer = (uintptr_t)data;
    assert((component == 21 || component == 23 || component == 25 || component == 27) && flags == 1);
    Speech speech = {.voice = wrong_voice ? 99 : 0x9a7458e0,
                     .partial = component == 27 ? remote_partial : component == 21 ? primary_partial : 0x3e590fc0,
                     .query_hash = component == 21 ? primary_query : component == 27 ? 0xb6c9de6a : 0,
                     .take = component == 21 ? primary_take : component == 23 ? other_take : 2};
    data[0x1c8] = component == 21 ? 42 : 43;
    memcpy(object + 0x1c8, &pointer, sizeof pointer);
    object[0x1f4] = component == 27 ? 5 : 1;
    object[0x1fc] = 2;
    object[0x200] = 1;
    object[0x214] = 5;
    object[0x2ac] = 0x12;
    memcpy(object + 0x288, primary_details.tags, sizeof primary_details.tags);
    object[0x298] = component == 23 ? 5 : component == 21 ? (uint8_t)primary_details.tag_count : 0;
    memcpy(data + 0xa30, &speech, offsetof(Speech, serial));
    data[0xa8d] = 8;
    return (uintptr_t)object;
}

static vise_status_t hook(void *ctx, const vise_hook_desc_v1 *desc, vise_handle_t *handle)
{
    assert(!ctx && handle && desc->expected_len == 16);
    if (desc->target_rva == 0x04f13310) {
        observe = desc->detour;
        *desc->original = (void *)original;
    } else if (desc->target_rva == 0x04fffb00) {
        locate = desc->detour;
        *desc->original = (void *)lookup;
    } else if (desc->target_rva == 0x04fff770) {
        if (skip_binding)
            return VISE_ERR_UNAVAILABLE;
        bind_wave = desc->detour;
        *desc->original = (void *)bind_original;
    } else if (desc->target_rva == 0x043d29d0) {
        if (skip_binding)
            return VISE_ERR_UNAVAILABLE;
        bind_speech = desc->detour;
        *desc->original = (void *)bind_speech_original;
    } else if (desc->target_rva == 0x043d2b80) {
        select_speech = desc->detour;
        *desc->original = (void *)select_speech_original;
    } else if (desc->target_rva == 0x020d7b90) {
        update_speech = desc->detour;
        *desc->original = (void *)update_speech_original;
    } else {
        assert(desc->target_rva == 0x051dc3c0);
        current = desc->detour;
        *desc->original = (void *)playing;
    }
    handle->id = ++next_handle_id;
    handle->generation = 1;
    return VISE_OK;
}

static vise_status_t unhook(void *ctx, vise_handle_t handle)
{
    assert(!ctx && vise_handle_valid(handle));
    ++unregistered_hooks;
    return VISE_OK;
}

static vise_status_t invoke(void *ctx, uint64_t hash, vise_native_ctx_v1 *call)
{
    static uint64_t nearby[] = {0, 0, 3, 0, 0, 21, 22, 23, 24, 25, 26};
    assert(!ctx && call->size == sizeof *call);
    call->return_count = 1;
    if (call->arg_count >= 2 && hash != 0xf9ace1e1a64a83b4ULL && hash != 0xf05489edd8a5d1d3ULL &&
        hash != 0xb6c9bc961ebc05ddULL)
        assert(call->args[0] + 1 == call->args[1]);
    TestReceiver *receiver = call->arg_count >= 2 && call->args[0] >= 61 && call->args[0] <= 63
        ? receivers + (call->args[0] - 61) : NULL;
    switch (hash) {
    case 0x6471f11ff69d8a77ULL:
        call->return_count = 2;
        call->returns[0] = 11;
        call->returns[1] = 12;
        break;
    case 0x8173b594dc070a03ULL:
        assert(call->arg_count == 4 && call->args[0] == 11 && call->args[3] == UINT32_MAX);
        *(uintptr_t *)call->args[2] = (uintptr_t)nearby;
        call->return_count = 0;
        break;
    case 0x9410969faaada3cbULL:
        call->returns[0] = script_thread;
        break;
    case 0xccdff9a55e50e9f7ULL:
        assert(!open_sets && script_thread && call->arg_count == 1 && !call->args[0]);
        ++open_sets;
        call->returns[0] = 91;
        break;
    case 0xf9ace1e1a64a83b4ULL:
        assert(open_sets && call->arg_count == 5 && call->args[3] == 91 && call->args[4] == 3);
        if (object_query_fails)
            return VISE_ERR_UNAVAILABLE;
        call->returns[0] = 3;
        break;
    case 0xf05489edd8a5d1d3ULL:
        assert(open_sets && call->arg_count == 2 && call->args[1] == 91 && call->args[0] < 3);
        call->returns[0] = call->args[0] + 101;
        break;
    case 0x81699b9b6375d40cULL:
        assert(open_sets && call->arg_count == 3 && call->args[0] == 11 && call->args[2] == 91);
        ++roster_queries;
        call->return_count = 0;
        break;
    case 0x539fe756aa0d1c8aULL:
        assert(open_sets && call->arg_count == 1 && call->args[0] == 91);
        call->returns[0] = invalid_roster ? 257 : 3;
        break;
    case 0xbf98232bc004eaacULL:
        assert(open_sets && !invalid_roster && call->arg_count == 1 && call->args[0] >= 101 && call->args[0] <= 103);
        call->return_count = 2;
        call->returns[0] = call->args[0] == 101 ? 21 : 27;
        call->returns[1] = call->returns[0] + 1;
        break;
    case 0xafe31a23e7fecc6dULL:
        assert(open_sets && call->arg_count == 1 && call->args[0] >= 101 && call->args[0] <= 103);
        call->return_count = 2;
        call->returns[0] = call->args[0] - 40;
        call->returns[1] = call->returns[0] + 1;
        break;
    case 0xefab646d8ed43960ULL:
        assert(open_sets && call->arg_count == 1 && call->args[0] == 91);
        --open_sets;
        ++destroyed_sets;
        call->return_count = 0;
        break;
    case 0xb6c9bc961ebc05ddULL: {
        assert(call->arg_count == 6 && !call->args[4] && !call->args[5]);
        float range;
        memcpy(&range, call->args + 2, sizeof range);
        assert(range == 15.0f);
        call->return_count = 2;
        if (test_models && call->args[3] == 0xcfb4ad68c80e22a4ULL) {
            call->returns[0] = 61;
            call->returns[1] = 62;
        }
        break;
    }
    case 0x5c8a0210f5d85ab9ULL:
        call->returns[0] = receiver != NULL;
        break;
    case 0x6def2c9a2589560cULL:
        assert(receiver);
        call->returns[0] = 0xcfb4ad68c80e22a4ULL;
        break;
    case 0x54a9d57abe784094ULL:
        assert(receiver);
        call->returns[0] = receiver->tuned;
        break;
    case 0x93d7d93c96518e53ULL:
        assert(receiver);
        ++volume_queries;
        call->returns[0] = 0x3f800000;
        break;
    case 0xd1f0e9882bd42914ULL:
    case 0xd225b15a307e896eULL:
        call->returns[0] = 1;
        break;
    case 0x6c660bb25792a0f9ULL:
        assert(call->arg_count == 3 && call->args[2] == 1);
        call->return_count = 2;
        if (receiver)
            memcpy((uint8_t *)call->returns + 8, &receiver->distance, sizeof receiver->distance);
        if (call->args[0] == 21)
            memcpy((uint8_t *)call->returns + 8, &distance, sizeof distance);
        if (call->args[0] == 23)
            memcpy((uint8_t *)call->returns + 8, &other_distance, sizeof other_distance);
        if (call->args[0] == 25) {
            float third_distance = 65;
            memcpy((uint8_t *)call->returns + 8, &third_distance, sizeof third_distance);
        }
        if (call->args[0] == 27) {
            float remote_distance = 145;
            memcpy((uint8_t *)call->returns + 8, &remote_distance, sizeof remote_distance);
        }
        break;
    case 0xcc532654bf7ae433ULL:
        call->returns[0] = call->args[0] == 21 ? primary_is_officer : call->args[0] >= 25 || other_take == 2;
        break;
    case 0x66f840526f8d374bULL:
        call->returns[0] = 1;
        break;
    case 0x338f7b0b33655e72ULL:
        call->returns[0] = 0;
        break;
    case 0xa05c61368d6f8dcaULL:
        call->returns[0] = call->args[0] == 21 ? talking : call->args[0] == 23 ? other_talking :
                           call->args[0] == 27 ? remote_officer : third_talking;
        break;
    case 0x56c92433b5671dd7ULL: {
        uint32_t component[0x5c / 4] = {(uint32_t)call->args[0]};
        component[0x50 / 4] = component[0x58 / 4] = call->args[0] == 27 ? 0x20 : 2;
        component[0x54 / 4] = wave_cursor && wave_cursor[1] ? component[0x50 / 4] : 0;
        assert(current((uintptr_t)component, 1));
        call->returns[0] = call->args[0] == 27 ? remote_context :
                           call->args[0] == 21 ? audio_context(primary_partial) : 0x062029f1;
        break;
    }
    case 0xf6740262543acd06ULL:
        call->returns[0] = wanted;
        break;
    case 0xe5d157829f6b52feULL:
        assert(call->arg_count == 3 && call->args[0] == 11 && !call->args[2]);
        call->return_count = 2;
        call->returns[0] = vehicle;
        call->returns[1] = vehicle ? vehicle + 1 : 0;
        break;
    case 0x383462bd52ad0e50ULL:
        assert(call->arg_count == 2 && (receiver || (vehicle && call->args[0] == vehicle)));
        call->returns[0] = receiver ? receiver->station : entity_station;
        break;
    case 0x0045375eef69681dULL:
        assert(!call->arg_count && vehicle);
        if (equipment_unavailable)
            return VISE_ERR_UNAVAILABLE;
        call->returns[0] = !no_receiver;
        break;
    case 0x1a222320871fded3ULL:
        assert(call->arg_count == 2 && vehicle && call->args[0] == vehicle);
        call->returns[0] = law_vehicle;
        break;
    case 0x2d6c7d8a73506b74ULL:
        assert(call->arg_count == 3 && !call->args[2] && (receiver || (vehicle && call->args[0] == vehicle)));
        call->returns[0] = receiver ? receiver->powered : radio_on;
        break;
    case 0x53342055dcf38688ULL:
        assert(call->arg_count == 1 && !call->args[0]);
        call->returns[0] = started;
        break;
    case 0xb5deb19a5eae58c6ULL:
        call->returns[0] = retuning;
        break;
    case 0x0329d4db2fc4c2d5ULL:
        call->returns[0] = station;
        break;
    case 0x82c12348be8ef532ULL:
        requested_station = (uint32_t)call->args[0];
        call->returns[0] = track;
        break;
    case 0x9f04fc8ddb7dc4caULL:
        if (failed_time)
            return VISE_ERR_UNAVAILABLE;
        memcpy(call->returns, &position, sizeof position);
        break;
    case 0xbd161dcea2827a85ULL:
        memcpy(call->returns, &duration, sizeof duration);
        break;
    default:
        break;
    }
    return VISE_OK;
}

static uint64_t image_size = 0xb06d000;
static uint32_t image_timestamp = 0x6af783d4;

static vise_status_t image(void *ctx, vise_target_image_info_v1 *info)
{
    assert(!ctx);
    info->build = (vise_str_view_t){"1.0.2.1", 7};
    info->coff_timestamp = image_timestamp;
    info->image_size = image_size;
    info->base_address = (uintptr_t)audio_memory - 0x09aeb630;
    return VISE_OK;
}

static vise_status_t on_tick(void *ctx, vise_tick_fn callback, void *user, vise_handle_t *handle)
{
    assert(!ctx && !user && handle);
    tick = callback;
    handle->id = ++next_handle_id;
    handle->generation = 1;
    return VISE_OK;
}

static vise_status_t off_tick(void *ctx, vise_handle_t handle)
{
    assert(!ctx && vise_handle_valid(handle));
    ++unregistered_tick;
    return VISE_OK;
}

static vise_status_t on_hud(void *ctx, vise_hud_fn callback, void *user, vise_handle_t *handle)
{
    assert(!ctx && !user && handle);
    hud = callback;
    handle->id = ++next_handle_id;
    handle->generation = 1;
    return VISE_OK;
}

static vise_status_t off_hud(void *ctx, vise_handle_t handle)
{
    assert(!ctx && vise_handle_valid(handle));
    ++unregistered_hud;
    return VISE_OK;
}

static vise_status_t on_key(void *ctx, vise_key_fn callback, void *user, vise_handle_t *handle)
{
    assert(!ctx && !user && handle);
    key = callback;
    handle->id = ++next_handle_id;
    handle->generation = 1;
    return VISE_OK;
}

static vise_status_t off_key(void *ctx, vise_handle_t handle)
{
    assert(!ctx && vise_handle_valid(handle));
    ++unregistered_key;
    return VISE_OK;
}

static void advance_lyric(Frame *frame, Caption next)
{
    for (int lane = LEAVING; lane < UPCOMING; ++lane)
        frame->lines[lane] = frame->lines[lane + 1];
    frame->lines[UPCOMING] = next;
}

static Frame sample_frame(unsigned dispatch_rows, unsigned lyric_steps)
{
    Editor editor;
    editor_begin(&editor, &defaults, &(Frame){0});
    Frame frame = editor.frozen;
    frame.lines[SECONDARY] = (Caption){.kind = OFFICER, .alpha = 1, .speaker = 'A',
        .zh = "注意路口！", .original = "Watch the intersection!"};
    frame.dispatch_ids[0] = UINT64_MAX - 2;
    if (dispatch_rows >= 2) {
        frame.dispatch_ids[1] = UINT64_MAX - 1;
        frame.lines[DISPATCH + 1] = (Caption){.kind = HELI, .alpha = 1,
            .zh = "已到达现场上空。", .original = "We're overhead now."};
    }
    if (dispatch_rows >= 3) {
        frame.dispatch_ids[2] = UINT64_MAX;
        frame.lines[DISPATCH + 2] = (Caption){.kind = CENTRAL, .alpha = 1,
            .zh = "收到，请保持联络。", .original = "Copy. Stay on this channel."};
    }
    if (lyric_steps >= 1)
        advance_lyric(&frame, (Caption){.kind = MUSIC, .alpha = 1,
            .zh = "天亮前再看一次海", .original = "One more tide before the dawn"});
    if (lyric_steps >= 2)
        advance_lyric(&frame, (Caption){.kind = MUSIC, .alpha = 1,
            .zh = "把星光留在身后", .original = "Leave the starlight in our wake"});
    return frame;
}

static void editor_test(vise_draw_api_v1 *draw)
{
    assert(hud_init((Style){0}));
    Editor editor;
    Frame empty = {0};
    editor_begin(&editor, &defaults, &empty);
    assert(editor.frozen.lines[ACTIVE].alpha && editor.frozen.lines[PRIMARY].alpha);
    Scene scene = {.layout = editor.draft, .edit = editor.view, .frame = editor.frozen, .show_speakers = true};
    hud_publish(&scene);
    begin_frame(1920, 1080);
    hud_draw(NULL, draw);
    end_frame(7, "build/editor.bmp");
    Geometry geometry = hud_geometry();
    scene.show_speakers = false;
    hud_publish(&scene);
    begin_frame(1920, 1080);
    hud_draw(NULL, draw);
    end_frame(7, NULL);
    assert(hud_geometry().groups[DIALOGUE].width < geometry.groups[DIALOGUE].width);
    scene.show_speakers = true;
    hud_publish(&scene);
    begin_frame(1920, 1080);
    hud_draw(NULL, draw);
    end_frame(7, NULL);
    assert(hud_geometry().groups[DIALOGUE].width == geometry.groups[DIALOGUE].width);
    Scene closed = {.layout = defaults, .animate_dispatch = true, .time_ms = 16};
    hud_publish(&closed);
    begin_frame(1920, 1080);
    hud_draw(NULL, draw);
    end_frame(0, NULL);
    for (unsigned index = 0; index < GROUP_COUNT; ++index)
        assert(geometry.groups[index].width > 10 && geometry.groups[index].height > 10);
    Box box = geometry.groups[DIALOGUE];
    float center = box.left + box.width / 2;
    editor_pointer(&editor, &geometry, center, box.top + 16, true);
    editor_pointer(&editor, &geometry, center - 192, box.top - 92, false);
    assert(editor.draft.channels[DIALOGUE].horizontal == defaults.channels[DIALOGUE].horizontal - 10);
    assert(editor.draft.channels[DIALOGUE].vertical == defaults.channels[DIALOGUE].vertical - 10);
    editor_key(&editor, 'Z', true);
    assert(!memcmp(&editor.draft, &defaults, sizeof defaults));
    editor_key(&editor, 'Y', true);
    assert(editor.draft.channels[DIALOGUE].horizontal == defaults.channels[DIALOGUE].horizontal - 10);
    editor_pointer(&editor, &geometry, box.left, box.top, true);
    editor_pointer(&editor, &geometry, box.left - 80, box.top - 40, true);
    assert(editor.draft.channels[DIALOGUE].size > defaults.channels[DIALOGUE].size);
    assert(editor_key(&editor, VK_ESCAPE, false) == KEEP_EDITING);
    assert(editor.draft.channels[DIALOGUE].size == defaults.channels[DIALOGUE].size);
    editor_pointer(&editor, &geometry, 0, 0, false);
    Box panel = editor_panel(&editor.view, &geometry);
    int buttons[] = {TAB_LYRICS, SMALLER, LANGUAGE, COLOR_FIRST + 2, OPACITY};
    for (unsigned index = 0; index < sizeof buttons / sizeof *buttons; ++index) {
        Box button = controls[buttons[index]];
        float horizontal = panel.left + button.left + button.width / 2;
        float vertical = panel.top + button.top + button.height / 2;
        editor_pointer(&editor, &geometry, horizontal, vertical, true);
        editor_pointer(&editor, &geometry, horizontal, vertical, false);
    }
    Channel changed = editor.draft.channels[SONG];
    assert(changed.size == defaults.channels[SONG].size - 1);
    assert(changed.language == CHINESE && changed.color == palette[2] && changed.opacity == 50);
    assert(editor_key(&editor, VK_RETURN, false) == COMMIT_EDIT);
    assert(editor_key(&editor, VK_ESCAPE, false) == DISCARD_EDIT);
    wchar_t path[1024];
    assert(GetFullPathNameW(L"build\\saved.ini", 1024, path, NULL));
    assert(CopyFileW(L"config\\settings.ini", path, FALSE));
    assert(GetPrivateProfileIntW(L"Subtitles", L"Diagnostics", 2, path) == 0);
    Layout loaded;
    layout_read(&loaded, path);
    assert(!memcmp(&loaded, &defaults, sizeof loaded));
    wchar_t stale[1100];
    assert(swprintf(stale, 1100, L"%ls.%lu.tmp", path, GetCurrentProcessId()) > 0);
    FILE *leftover = _wfopen(stale, L"wb");
    assert(leftover);
    fputs("stale", leftover);
    fclose(leftover);
    editor.draft.channels[DIALOGUE].language = TRADITIONAL;
    editor.draft.channels[SONG].language = TRADITIONAL_BILINGUAL;
    assert(layout_save(&editor.draft, path));
    layout_read(&loaded, path);
    assert(!memcmp(&loaded, &editor.draft, sizeof loaded));
    assert(GetPrivateProfileIntW(L"Subtitles", L"DualVoices", 0, path) == 1);
    for (int repeat = 0; repeat < HISTORY_LIMIT + 3; ++repeat)
        editor_key(&editor, repeat % 2 ? VK_LEFT : VK_RIGHT, false);
    assert(editor.index == HISTORY_LIMIT - 1);
    scene.layout = loaded;
    scene.edit = editor.view;
    hud_publish(&scene);
    begin_frame(1920, 1080);
    hud_draw(NULL, draw);
    end_frame(7, NULL);
    scene.edit = (EditorView){0};
    scene.frame = sample_frame(1, 0);
    scene.layout = defaults;
    hud_publish(&scene);
    begin_frame(1920, 1080);
    hud_draw(NULL, draw);
    end_frame(7, "build/layout.bmp");
    scene.frame = sample_frame(2, 1);
    scene.frame.shift = 0.5f;
    hud_publish(&scene);
    begin_frame(1920, 1080);
    hud_draw(NULL, draw);
    end_frame(9, "build/transition.bmp");
    scene.layout.channels[SONG].enabled = false;
    hud_publish(&scene);
    begin_frame(1920, 1080);
    hud_draw(NULL, draw);
    end_frame(5, NULL);
    Caption converted = {.kind = NPC, .language = TRADITIONAL, .zh = "车门", .original = "车站"};
    Caption expected = {.kind = NPC, .language = CHINESE, .zh = "車門", .original = "车站"};
    static uint8_t reference[CANVAS_WIDTH * CANVAS_HEIGHT * 4];
    memcpy(reference, hud_rasterize(&expected, false), sizeof reference);
    assert(!memcmp(reference, hud_rasterize(&converted, false), sizeof reference));
    expected.language = BILINGUAL;
    converted.language = TRADITIONAL_BILINGUAL;
    assert(memcmp(reference, hud_rasterize(&expected, false), sizeof reference));
    memcpy(reference, hud_rasterize(&expected, false), sizeof reference);
    assert(!memcmp(reference, hud_rasterize(&converted, false), sizeof reference));
    Caption tall = {.kind = NPC, .language = BILINGUAL, .alpha = 1,
        .zh = "这是一段很长的第一行字幕，用来测试多行折行后的高度覆盖范围，看看高字幕切换到单行短字幕后上方是否残留像素。",
        .original = "This is a long bilingual caption used to verify dirty region clearing when switching back to a short single line."};
    assert(hud_rasterize(&tall, false));
    Caption short_line = {.kind = NPC, .language = CHINESE, .alpha = 1, .zh = "短句"};
    const uint8_t *pixels = hud_rasterize(&short_line, false);
    assert(pixels);
    for (int row = 0; row < 120; ++row)
        for (int col = 0; col < CANVAS_WIDTH; ++col)
            assert(pixels[(row * CANVAS_WIDTH + col) * 4 + 3] == 0);
    hud_close();
    begin_frame(1920, 1080);
    hud_draw(NULL, draw);
    end_frame(0, NULL);
}

static void expect_draws(vise_draw_api_v1 *draw, unsigned expected)
{
    tick(NULL, 0.1);
    begin_frame(1920, 1080);
    hud(NULL, draw);
    end_frame(expected, NULL);
}

static void expect_held(vise_draw_api_v1 *draw, unsigned other)
{
    expect_draws(draw, other + 1);
    tick(NULL, 3.6);
    expect_draws(draw, other);
}

static void speaker_test(vise_draw_api_v1 *draw)
{
    talking = true;
    other_take = 7;
    expect_draws(draw, 0);
    assert(tags[PRIMARY] == 'A');
    other_talking = true;
    expect_draws(draw, 1);
    expect_draws(draw, 2);
    assert(tags[SECONDARY] == 'B');
    talking = false;
    expect_draws(draw, 1);
    other_take = 1;
    expect_draws(draw, 0);
    assert(tags[PRIMARY] == 'B');
    talking = true;
    expect_draws(draw, 1);
    assert(tags[SECONDARY] == 'A');
    expect_draws(draw, 1);
    talking = other_talking = false;
    expect_draws(draw, 0);
    primary_take = other_take = 2;
    primary_is_officer = true;
    talking = other_talking = true;
    expect_draws(draw, 0);
    expect_draws(draw, 1);
    assert(tags[PRIMARY] == 'A' && tags[SECONDARY] == 'B');
    primary_is_officer = talking = other_talking = false;
    tick(NULL, 12.5);
    primary_take = 1;
    other_take = 7;
    other_talking = true;
    expect_draws(draw, 0);
    assert(tags[PRIMARY] == 'A');
    other_talking = false;
    other_take = 2;
    expect_draws(draw, 0);
}

static void officer_test(vise_draw_api_v1 *draw)
{
    tick(NULL, 12.5);
    wanted = 0;
    distance = 38.9f;
    primary_take = 2;
    talking = true;
    expect_draws(draw, 0);
    expect_draws(draw, 0);
    distance = 5;
    expect_draws(draw, 1);
    assert(!officer_lanes[PRIMARY]);
    talking = false;
    expect_draws(draw, 0);
    primary_is_officer = talking = true;
    distance = 38.9f;
    expect_draws(draw, 0);
    expect_draws(draw, 1);
    assert(officer_lanes[PRIMARY] && tags[PRIMARY] == 'A');
    unsigned changes = dialogue_changes;
    distance = 14.9f;
    primary_details.tag_count = 0;
    primary_take = 17;
    expect_draws(draw, 0);
    expect_draws(draw, 1);
    distance = 8;
    expect_draws(draw, 1);
    distance = 38.9f;
    expect_draws(draw, 1);
    assert(officer_calls == 1 && radio_tag == 'A' && dialogue_changes == changes);
    other_talking = true;
    expect_draws(draw, 1);
    expect_draws(draw, 2);
    assert(officer_lanes[PRIMARY] && tags[PRIMARY] == 'B');
    talking = other_talking = false;
    expect_held(draw, 0);
    primary_details.tag_count = 2;
    talking = true;
    expect_draws(draw, 0);
    expect_draws(draw, 1);
    assert(dialogue_changes == changes + 2 && officer_calls == 1 && officer_lanes[PRIMARY]);
    talking = false;
    expect_draws(draw, 0);
    primary_is_officer = true;
    primary_take = 1;
    talking = true;
    expect_draws(draw, 0);
    expect_draws(draw, 1);
    assert(officer_lanes[PRIMARY] && tags[PRIMARY] == 'A');
    talking = primary_is_officer = false;
    expect_draws(draw, 0);
    distance = 1;
    other_take = 7;
    talking = other_talking = true;
    expect_draws(draw, 0);
    expect_draws(draw, 2);
    assert(!officer_lanes[PRIMARY] && !officer_lanes[SECONDARY]);
    third_talking = true;
    expect_draws(draw, 1);
    expect_draws(draw, 2);
    assert(!officer_lanes[PRIMARY] && officer_lanes[SECONDARY]);
    talking = other_talking = third_talking = false;
    expect_draws(draw, 0);
    other_take = 2;
    wanted = 2;
}

static bool separate(Box first, Box second)
{
    return !first.width || !second.width || first.left + first.width <= second.left + 0.01f ||
        second.left + second.width <= first.left + 0.01f || first.top + first.height <= second.top + 0.01f ||
        second.top + second.height <= first.top + 0.01f;
}

static Geometry render_stack(vise_draw_api_v1 *draw, Scene *scene, uint64_t now, unsigned count, const char *path)
{
    scene->time_ms = now;
    hud_publish(scene);
    begin_frame((int)draw->viewport_width, (int)draw->viewport_height);
    hud_draw(NULL, draw);
    end_frame(count, path);
    Geometry geometry = hud_geometry();
    for (unsigned lane = PRIMARY; lane <= PROGRAM; ++lane) {
        Box area = geometry.occupied[lane];
        assert(separate(area, geometry.groups[SONG]));
        for (unsigned other = lane + 1; other <= PROGRAM; ++other)
            assert(separate(area, geometry.occupied[other]));
    }
    return geometry;
}

static void stack_test(vise_draw_api_v1 *draw)
{
    assert(hud_init((Style){0}));
    Scene scene = {.layout = defaults, .frame = sample_frame(3, 1), .show_speakers = true,
                   .animate_dispatch = true};
    render_stack(draw, &scene, 0, 9, NULL);
    float initial = draw_opacity(1);
    render_stack(draw, &scene, 40, 9, NULL);
    assert(initial > 0 && initial < draw_opacity(1) && draw_opacity(1) < 1);
    Geometry full = render_stack(draw, &scene, 120, 9, "build/dispatch.bmp");
    assert(draw_opacity(1) == 1 && draw_opacity(2) == 1 && draw_opacity(3) == 1);
    assert(full.occupied[DISPATCH].top < full.occupied[DISPATCH + 1].top);
    float third = full.occupied[DISPATCH + 2].top;
    assert(full.occupied[DISPATCH + 1].top < third);
    scene.frame.dispatch_ids[1] = 0;
    scene.frame.lines[DISPATCH + 1] = (Caption){0};
    render_stack(draw, &scene, 170, 9, NULL);
    assert(draw_opacity(2) == 0.5f);
    Geometry start = render_stack(draw, &scene, 220, 8, NULL);
    Geometry halfway = render_stack(draw, &scene, 310, 8, NULL);
    Geometry end = render_stack(draw, &scene, 400, 8, NULL);
    assert(start.occupied[DISPATCH + 2].top == third && halfway.occupied[DISPATCH + 2].top < third);
    assert(halfway.occupied[DISPATCH + 2].top > end.occupied[DISPATCH + 2].top);
    assert(end.occupied[DISPATCH].top == full.occupied[DISPATCH].top);
    scene.frame = sample_frame(3, 1);
    scene.frame.dispatch_ids[0] = 3;
    scene.frame.dispatch_ids[1] = 1;
    scene.frame.dispatch_ids[2] = 2;
    Geometry reordered = render_stack(draw, &scene, 600, 9, NULL);
    assert(reordered.occupied[DISPATCH + 1].top < reordered.occupied[DISPATCH + 2].top);
    assert(reordered.occupied[DISPATCH + 2].top < reordered.occupied[DISPATCH].top);
    Scene corner = {.layout = defaults, .show_speakers = true, .animate_dispatch = true};
    corner.frame = (Frame){.dispatch_ids = {31, 32, 33}};
    corner.frame.lines[DISPATCH] = (Caption){.kind = CENTRAL, .alpha = 0.64f,
        .zh = "各单位注意，东侧路口已经恢复通行。", .original = "All units, the eastern intersection is now clear."};
    corner.frame.lines[DISPATCH + 1] = (Caption){.kind = OFFICER, .alpha = 0.64f,
        .zh = "收到。", .original = "Copy."};
    corner.frame.lines[DISPATCH + 2] = (Caption){.kind = HELI, .alpha = 1,
        .zh = "已到达上空。", .original = "We're overhead."};
    render_stack(draw, &corner, 610, 3, NULL);
    Geometry mixed = render_stack(draw, &corner, 740, 3, "build/dispatch-corner.bmp");
    assert(draw_left(0) >= 48 && draw_left(0) < 75);
    assert(abs(draw_left(0) - draw_left(1)) <= 3 && abs(draw_left(0) - draw_left(2)) <= 3);
    assert(mixed.occupied[DISPATCH].top < mixed.occupied[DISPATCH + 1].top);
    assert(mixed.occupied[DISPATCH + 1].top < mixed.occupied[DISPATCH + 2].top);
    corner.frame.dispatch_ids[0] = 34;
    render_stack(draw, &corner, 750, 3, NULL);
    Geometry fourth = render_stack(draw, &corner, 960, 3, NULL);
    assert(fabsf(fourth.occupied[DISPATCH + 1].top - mixed.occupied[DISPATCH].top) < 0.01f);
    assert(fourth.occupied[DISPATCH].top > fourth.occupied[DISPATCH + 2].top);
    Editor editor;
    editor_begin(&editor, &defaults, &scene.frame);
    assert(editor.frozen.lines[DISPATCH].alpha && !editor.frozen.lines[DISPATCH + 1].alpha &&
           !editor.frozen.lines[DISPATCH + 2].alpha);
    for (int group = 0; group < GROUP_COUNT; ++group) {
        scene.layout.channels[group].horizontal = 50;
        scene.layout.channels[group].vertical = 50;
    }
    int resolutions[][2] = {{1280, 720}, {1280, 1024}, {3440, 1440}, {3840, 2160}, {1920, 1080}};
    for (unsigned index = 0; index < sizeof resolutions / sizeof *resolutions; ++index) {
        draw->viewport_width = (float)resolutions[index][0];
        draw->viewport_height = (float)resolutions[index][1];
        render_stack(draw, &scene, 800 + index * 200, 9, NULL);
    }
    scene.layout = defaults;
    scene.layout.channels[DISPATCHES].vertical = 100;
    scene.layout.channels[DISPATCHES].horizontal = 100;
    render_stack(draw, &scene, 2000, 9, NULL);
    scene.frame = (Frame){0};
    scene.animate_dispatch = false;
    render_stack(draw, &scene, 2010, 0, NULL);
    scene.layout = defaults;
    scene.frame = sample_frame(3, 2);
    scene.frame.lines[PRIMARY].speaker = 'A';
    scene.frame.lines[SECONDARY] = (Caption){.kind = NPC, .speaker = 'B', .alpha = 1,
        .zh = "好啊，我也想去海边。", .original = "Sure, I'd like to see the beach too."};
    Geometry tagged = render_stack(draw, &scene, 2020, 9, "build/speakers.bmp");
    printf("Lyrics visible right margin at 1920x1080: %d px\n", right_gap());
    assert(right_gap() >= 20 && right_gap() <= 35);
    scene.frame.lines[PRIMARY].speaker = 0;
    Geometry plain = render_stack(draw, &scene, 2030, 9, NULL);
    assert(plain.groups[DIALOGUE].width < tagged.groups[DIALOGUE].width);
    scene.show_speakers = false;
    Geometry hidden = render_stack(draw, &scene, 2040, 9, NULL);
    scene.frame.lines[PRIMARY].speaker = 'B';
    Geometry still_hidden = render_stack(draw, &scene, 2050, 9, NULL);
    assert(still_hidden.groups[DIALOGUE].width == hidden.groups[DIALOGUE].width);
    assert(hidden.groups[DIALOGUE].width < plain.groups[DIALOGUE].width);
    scene.frame = (Frame){0};
    scene.frame.lines[ACTIVE] = (Caption){.kind = MUSIC, .alpha = 1, .zh = "风"};
    Box narrow = render_stack(draw, &scene, 2100, 1, NULL).groups[SONG];
    assert(narrow.width < 120 && right_gap() >= 20 && right_gap() <= 35);
    scene.frame.lines[PREVIOUS] = (Caption){.kind = MUSIC, .alpha = 1, .zh = "沿着海岸一路向南"};
    Box wide = render_stack(draw, &scene, 2110, 2, NULL).groups[SONG];
    assert(wide.width > narrow.width * 2 && right_gap() >= 20 && right_gap() <= 35);
    assert(fabsf(wide.left + wide.width - narrow.left - narrow.width) < 0.01f);
    scene.layout.channels[SONG].horizontal = 82;
    scene.layout.channels[SONG].size = 34;
    render_stack(draw, &scene, 2112, 2, NULL);
    assert(right_gap() >= 25 && right_gap() <= 45);
    scene.layout.channels[SONG] = defaults.channels[SONG];
    scene.layout.channels[SONG].horizontal = 50;
    Box centered = render_stack(draw, &scene, 2115, 2, NULL).groups[SONG];
    assert(fabsf(centered.left + centered.width / 2 - 960) < 0.01f);
    scene.layout.channels[SONG].horizontal = 100;
    wide = render_stack(draw, &scene, 2120, 2, NULL).groups[SONG];
    scene.frame.lines[PREVIOUS].alpha = 0;
    narrow = render_stack(draw, &scene, 2130, 1, NULL).groups[SONG];
    assert(right_gap() >= 20 && right_gap() <= 35);
    assert(fabsf(wide.left + wide.width - narrow.left - narrow.width) < 0.01f);
    hud_close();
}

static void receiver_test(vise_draw_api_v1 *draw)
{
    script_thread = true;
    receivers[0] = (TestReceiver){.station = 777, .distance = 12, .powered = true};
    receivers[1] = (TestReceiver){.tuned = 779, .distance = 5, .powered = true};
    receivers[2] = (TestReceiver){.station = 880, .distance = 1};
    station = vehicle = 0;
    track = 123;
    position = 3.5f;
    tick(NULL, 0.5);
    assert(requested_station == 779 && !open_sets && destroyed_sets);
    expect_draws(draw, 0);
    position += 0.1f;
    expect_draws(draw, 3);
    receivers[1].powered = false;
    expect_draws(draw, 0);
    assert(requested_station == 777);
    position += 0.1f;
    expect_draws(draw, 3);
    receivers[0].distance = 12.01f;
    position += 0.1f;
    expect_draws(draw, 0);
    receivers[0].distance = 2;
    receivers[0].station = 0x077e9145;
    receivers[0].tuned = 779;
    expect_draws(draw, 0);
    receivers[0].station = receivers[0].tuned = 0;
    expect_draws(draw, 0);
    receivers[0].station = 777;
    object_query_fails = test_models = true;
    unsigned before = destroyed_sets;
    tick(NULL, 0.5);
    assert(!open_sets && destroyed_sets == before + 1);
    position += 0.1f;
    expect_draws(draw, 3);
    tick(NULL, 0.5);
    expect_draws(draw, 0);
    position += 0.1f;
    expect_draws(draw, 3);
    failed_time = true;
    expect_draws(draw, 0);
    failed_time = false;
    object_query_fails = script_thread = false;
    vehicle = 31;
    station = entity_station = 888;
    started = true;
    radio_on = false;
    position += 0.1f;
    expect_draws(draw, 0);
    radio_on = true;
    expect_draws(draw, 3);
    assert(requested_station == 888);
    no_receiver = true;
    position += 0.1f;
    expect_draws(draw, 0);
    law_vehicle = true;
    no_receiver = false;
    position += 0.1f;
    expect_draws(draw, 0);
    equipment_unavailable = true;
    expect_draws(draw, 0);
    law_vehicle = false;
    expect_draws(draw, 3);
    equipment_unavailable = false;
    vehicle = 0;
    expect_draws(draw, 0);
    position += 0.1f;
    expect_draws(draw, 3);
    assert(requested_station == 777);
    receivers[0].powered = false;
    expect_draws(draw, 0);
    test_models = false;
    station = track = 0;
    expect_draws(draw, 0);
    assert(!volume_queries);
    puts("Verified closest powered radio, tuned station, distance, stale clock, car priority and cleanup");
}

static void dispatched_speech_test(vise_draw_api_v1 *draw, uint8_t *sound)
{
    static const uint32_t reports[][2] = {
        {0x3670a195, 0x322c9088}, {0xd5280a3d, 0x46fe912e},
        {0x0445abe2, 0x08c14493}, {0x8e2b127b, 0x2aafd627}
    };
    unsigned previous = dialogue_changes, calls = officer_calls, plays = cursor_lines;
    remote_partial = 0xf82a2537;
    remote_context = 0xea2f6186;
    memcpy(sound + 0x110, &remote_partial, sizeof remote_partial);
    for (unsigned repeat = 0; repeat < 4; ++repeat) {
        remote_officer = true;
        assert(bind_speech(sound) == 1);
        wave_cursor[1] = 0;
        expect_draws(draw, 1);
        remote_officer = false;
        wave_cursor[1] = UINT32_MAX;
        expect_draws(draw, 1);
    }
    remote_officer = true;
    assert(bind_speech(sound) == 1);
    wave_cursor[3] &= ~CURSOR_MIXED;
    for (unsigned step = 1; step <= 3; ++step) {
        wave_cursor[1] = step * 9600;
        expect_draws(draw, 1);
    }
    assert(dialogue_changes == previous && officer_calls == calls && cursor_lines == plays);
    wave_cursor[3] |= CURSOR_MIXED;
    for (unsigned step = 4; step <= 6; ++step) {
        wave_cursor[1] = step * 9600;
        expect_draws(draw, step == 6 ? 2 : 1);
    }
    assert(dialogue_changes == previous + 1 && officer_lanes[PRIMARY] && cursor_lines == plays);
    remote_officer = false;
    wave_cursor[1] = UINT32_MAX;
    expect_draws(draw, 1);
    for (unsigned index = 0; index < sizeof reports / sizeof *reports; ++index) {
        remote_partial = reports[index][0];
        remote_context = reports[index][1];
        memcpy(sound + 0x110, &remote_partial, sizeof remote_partial);
        remote_officer = true;
        assert(bind_speech(sound) == 1);
        wave_cursor[1] = 0;
        expect_draws(draw, 1);
        wave_cursor[1] = 4800;
        expect_draws(draw, 1);
        wave_cursor[1] = 14400;
        expect_draws(draw, 2);
        assert(officer_calls == calls + index + 1 && cursor_lines == plays + index + 1);
        assert(radio_tag && dialogue_changes == previous + 1);
        remote_officer = false;
        wave_cursor[1] = UINT32_MAX;
        expect_held(draw, 1);
    }
    remote_partial = 0x3e590fc0;
    remote_context = 0x062029f1;
    puts("Verified silent dispatched speakers, late mixed speech and four radio contexts with no duplicate dialogue");
}

static void speech_mix_test(const uint8_t *input)
{
    uint8_t sound[0x130], parameters[0x54] = {0};
    const uint16_t filters[] = {3400, 71, 300, 71}, source[] = {4500, 200}, sends[] = {1, 2, 3, 4};
    const uint32_t routing[] = {0x12345678, 0xabcdef01}, positions[] = {0, 0, 41, 60, 58, 58};
    const uint16_t invalid = UINT16_MAX;
    memcpy(sound, input, sizeof sound);
    memcpy(sound + 0x94, source, sizeof source);
    memcpy(parameters + 0x20, filters, sizeof filters);
    memcpy(parameters + 0x3c, sends, sizeof sends);
    memcpy(parameters + 0x44, routing, sizeof routing);
    assert(update_speech);
    for (unsigned index = 0; index < sizeof positions / sizeof *positions; ++index) {
        memcpy(sound + 0x114, positions + index, sizeof positions[index]);
        assert(update_speech(sound, 17, parameters));
    }
    sound[0x10a] = 2;
    assert(!update_speech(sound, 16, parameters));
    sound[0x10c] = 0xff;
    assert(update_speech(sound, 17, parameters));
    sound[0x110] = 0xff;
    assert(update_speech(sound, 17, parameters));
    sound[0x108] = 9;
    assert(update_speech(sound, 17, parameters));
    memcpy(sound + 0x126, &invalid, sizeof invalid);
    assert(!update_speech(sound, 16, parameters));
    memcpy(sound + 0x126, input + 0x126, sizeof invalid);
    memcpy(sound + 0xb4, &invalid, sizeof invalid);
    sound[0x108] = 10;
    assert(update_speech(sound, 17, parameters));
    assert(speech_updates == 12);
}

static void prepare_speech(uint8_t *sound, uint32_t partial)
{
    static const uint8_t definition[] = {4, 1, 2, 3, 4};
    uintptr_t pointer = (uintptr_t)definition;
    uint16_t pair[] = {8, 1}, channel = 37, no_parent = UINT16_MAX;
    uint32_t voice = 0x9a7458e0;
    memcpy(sound + 0x18, &pointer, sizeof pointer);
    sound[0x78] = 42;
    sound[0x7f] = 0xa3;
    memcpy(sound + 0xe0, &no_parent, sizeof no_parent);
    memcpy(sound + 0x108, pair, sizeof pair);
    memcpy(sound + 0x10c, &voice, sizeof voice);
    memcpy(sound + 0x110, &partial, sizeof partial);
    memcpy(sound + 0x126, &channel, sizeof channel);
    prepare_channel(speech_bank);
    wave_cursor[3] |= CURSOR_MIXED;
    memcpy(wave_objects[channel] + 0x68, pair, sizeof pair);
}

static void tagged_speech_test(vise_draw_api_v1 *draw, unsigned other)
{
    uint8_t sound[0x130] = {0};
    SpeechDetails saved = primary_details;
    unsigned changes = dialogue_changes, calls = officer_calls, plays = cursor_lines;
    primary_partial = 0xd5280a3d;
    primary_query = 0xb6c9de6a;
    primary_take = 2;
    primary_is_officer = talking = true;
    distance = 28.0f;
    prepare_speech(sound, primary_partial);
    assert(bind_speech(sound) == 1);
    primary_details = (SpeechDetails){.tags = {0xb6435a42, 0x46fe912e}, .tag_count = 2};
    expect_draws(draw, other);
    wave_cursor[3] &= ~CURSOR_MIXED;
    wave_cursor[1] = 4800;
    expect_draws(draw, other);
    wave_cursor[1] = 9600;
    expect_draws(draw, other);
    wave_cursor[3] |= CURSOR_MIXED;
    wave_cursor[1] = 14400;
    expect_draws(draw, other);
    primary_details.tag_count = 5;
    wave_cursor[1] = 19200;
    expect_draws(draw, other + 1);
    assert(officer_calls == calls + 1 && cursor_lines == plays + 1 && dialogue_changes == changes);
    char speaker = radio_tag;
    talking = false;
    wave_cursor[1] = UINT32_MAX;
    expect_held(draw, other);
    primary_details = (SpeechDetails){.tags = {0x46fe912e, 0xb6435a42}, .tag_count = 1};
    talking = true;
    assert(bind_speech(sound) == 1);
    wave_cursor[1] = 4800;
    expect_draws(draw, other);
    wave_cursor[1] = 9600;
    expect_draws(draw, other);
    wave_cursor[1] = 14400;
    expect_draws(draw, other + 1);
    assert(dialogue_changes == changes + 1 && officer_calls == calls + 1 && tags[PRIMARY] == speaker);
    talking = false;
    wave_cursor[1] = UINT32_MAX;
    expect_draws(draw, other);
    primary_details.tag_count = 0;
    talking = true;
    assert(bind_speech(sound) == 1);
    wave_cursor[1] = 4800;
    expect_draws(draw, other);
    primary_details.tag_count = 2;
    wave_cursor[1] = 9600;
    expect_draws(draw, other + 1);
    assert(dialogue_changes == changes + 1 && officer_calls == calls + 2 && cursor_lines == plays + 2);
    assert(radio_tag == speaker);
    talking = primary_is_officer = false;
    wave_cursor[1] = UINT32_MAX;
    expect_held(draw, other);
    primary_details = saved;
    primary_partial = 0x3e590fc0;
    primary_query = 0;
    primary_take = 1;
    puts("Verified nearby officer radio tags, mixed output, field reuse, late tags and shared speaker letter");
}

static void speech_binding_test(vise_draw_api_v1 *draw)
{
    uint8_t sound[0x130] = {0};
    uint32_t voice = 0x9a7458e0, partial = 0x3e590fc0;
    prepare_speech(sound, partial);
    assert(select_speech && bind_speech);
    assert(select_speech(sound, voice, 0, partial, 2, 0, 0));
    unsigned before = cursor_lines;
    sound[0x10a] = 2;
    assert(bind_speech(sound) == 1);
    wave_cursor[1] = 4800;
    expect_draws(draw, 1);
    wave_cursor[1] = 14400;
    expect_draws(draw, 1);
    assert(cursor_lines == before);
    sound[0x10a] = 1;
    assert(bind_speech(sound) == 1);
    speech_mix_test(sound);
    expect_draws(draw, 1);
    expect_draws(draw, 1);
    assert(cursor_lines == before);
    wave_cursor[1] = 24000;
    expect_draws(draw, 2);
    assert(cursor_lines == before + 1);
    primary_take = 1;
    primary_query = 0xb6c9de6a;
    primary_is_officer = talking = true;
    wave_cursor[1] += 9600;
    expect_draws(draw, 2);
    wave_cursor[1] += 9600;
    expect_draws(draw, 2);
    assert(officer_lanes[PRIMARY] && cursor_lines == before + 1);
    primary_query = 0xaaaabbbb;
    expect_draws(draw, 1);
    expect_draws(draw, 1);
    primary_is_officer = talking = false;
    primary_query = 0;
    wave_cursor[1] = UINT32_MAX;
    expect_draws(draw, 1);
    invalid_roster = script_thread = true;
    tick(NULL, 0.5);
    assert(roster_queries && !open_sets);
    invalid_roster = false;
    unsigned previous = dialogue_changes;
    unsigned previous_queries = roster_queries;
    remote_officer = wrong_voice = true;
    voice = 99;
    memcpy(sound + 0x10c, &voice, sizeof voice);
    assert(bind_speech(sound) == 1);
    wave_cursor[1] = 4800;
    tick(NULL, 0.1);
    assert(roster_queries == previous_queries + 1 && !open_sets);
    wave_cursor[1] = 14400;
    expect_draws(draw, 1);
    assert(dialogue_changes == previous && cursor_lines == before + 1);
    wave_cursor[1] = 24000;
    expect_draws(draw, 2);
    assert(!open_sets && roster_queries == previous_queries + 1 && officer_lanes[PRIMARY]);
    assert(dialogue_changes == previous + 1 && cursor_lines == before + 1);
    wave_cursor[1] = UINT32_MAX;
    remote_officer = false;
    expect_draws(draw, 1);
    dispatched_speech_test(draw, sound);
    wrong_voice = script_thread = false;
    puts("Verified speech selection, direct channel binding, stale slot rejection and actor deduplication");
}

static void read_trace_file(const wchar_t *root, char *text, size_t capacity)
{
    wchar_t pattern[256], path[512] = {0};
    swprintf(pattern, 256, L"%ls\\plugins\\ViceSubNative\\audio-trace-*-%lu.log", root, GetCurrentProcessId());
    WIN32_FIND_DATAW found;
    HANDLE search = FindFirstFileW(pattern, &found);
    assert(search != INVALID_HANDLE_VALUE);
    FILETIME newest = {0};
    do {
        if (CompareFileTime(&newest, &found.ftLastWriteTime) < 0) {
            newest = found.ftLastWriteTime;
            swprintf(path, 512, L"%ls\\plugins\\ViceSubNative\\%ls", root, found.cFileName);
        }
    } while (FindNextFileW(search, &found));
    FindClose(search);
    FILE *log = _wfopen(path, L"rb");
    assert(log);
    size_t length = fread(text, 1, capacity - 1, log);
    assert(length && feof(log));
    text[length] = 0;
    fclose(log);
}

static void mark_test(void)
{
    static Playback playback;
    static Observations observations;
    assert(trace_open(L"build\\marks"));
    Frame live = {0};
    live.lines[PRIMARY] = (Caption){.alpha = 1, .kind = OFFICER, .speaker = 'B', .zh = "私密测试"};
    live.lines[DISPATCH + 2] = (Caption){.alpha = 0.7f, .kind = CENTRAL, .original = "Private sample"};
    playback.voices[PRIMARY].recording.address = 0x12345;
    playback.dispatch[2].recording.address = 0x9876;
    playback.dispatch[2].previous.id = 1;
    observations.mix_count = 1;
    observations.mix[0] = (SpeechMix){.channel = 17, .bank = 3, .index = 19, .voice = 12, .partial = 0x3670a195,
                                      .low_pass = 3500, .high_pass = 200, .position = 41};
    trace_audio(1000, &observations, 0);
    observations.mix[0].position = 171;
    observations.mix[0].low_pass = 3300;
    trace_audio(1130, &observations, 0);
    playback.now = 1350;
    trace_input('M', &playback, &live);
    live.lines[PRIMARY].alpha = live.lines[DISPATCH + 2].alpha = 0;
    playback.now = 7200;
    observations.mix_count = 0;
    trace_audio(playback.now, &observations, 0);
    trace_input('M', &playback, &live);
    trace_close();
    char text[8192];
    read_trace_file(L"build\\marks", text, sizeof text);
    assert(strstr(text, "mark-line t=1350 id=1 lane=dialogue0 address=00012345 kind=1 tag=B held=0"));
    assert(strstr(text, "mark-line t=1350 id=1 lane=dispatch2 address=00009876 kind=2 tag=- held=1"));
    assert(strstr(text, "mark-mix t=1350 id=1 ageMs=220 channel=17 bank=3 index=19 voice=0000000c context=322c9088 "
                        "speechMs=171 lpHz=3300 hpHz=200"));
    assert(strstr(text, "mark t=7200 id=2") && !strstr(text, "mark-mix t=7200") && !strstr(text, "mark-line t=7200"));
    assert(!strstr(text, "私密测试") && !strstr(text, "Private sample"));
    puts("Verified marker snapshots, retained captions, mix expiry and omitted subtitle text");
}

static void trace_test(vise_host_api_v1 *api, vise_draw_api_v1 *draw)
{
    wchar_t settings[1024];
    assert(GetFullPathNameW(L"build\\plugins\\ViceSubNative\\settings.ini", 1024, settings, NULL));
    assert(WritePrivateProfileStringW(L"Subtitles", L"Diagnostics", L"2", settings));
    HMODULE plugin = LoadLibraryW(L"dist\\ViceSubNative.asi");
    assert(plugin);
    vise_plugin_entry_fn init = (vise_plugin_entry_fn)(void *)GetProcAddress(plugin, "vise_plugin_init");
    vise_plugin_shutdown_fn stop = (vise_plugin_shutdown_fn)(void *)GetProcAddress(plugin, "vise_plugin_shutdown");
    vise_plugin_info_v1 info = {0};
    assert(init && stop && init(api, &info) == VISE_OK);
    assert(WritePrivateProfileStringW(L"Subtitles", L"Diagnostics", L"0", settings));
    vehicle = station = track = wanted = 0;
    uint32_t stem[] = {0x54414441, 0xff250001, 2, 64, 0, 0, 0, 0, 0, 15, 0, 0x48000000, 0, 0x55000000};
    const uint32_t *object[] = {stem, NULL, stem + 4};
    assert(observe(object, 0, 0x55) == 2);
    prepare_channel(stem);
    wave_cursor[1] = 4800;
    expect_draws(draw, 1);
    wave_cursor[1] = 14400;
    expect_draws(draw, 1);
    wave_cursor[1] = UINT32_MAX;
    stem[9] = 99;
    assert(observe(object, 0, 0x55) == 2);
    uint32_t empty[] = {0x54414441, 0xff020001, 1, 40, 9, 3, 4};
    const uint32_t *missing[] = {empty, NULL, empty + 4};
    assert(observe(missing, 0, 0x55) == 2);
    empty[3] = 48;
    assert(observe(missing, 0, 0x55) == 2);
    expect_draws(draw, 1);
    uint32_t header[] = {0x54414441, 0xff020001, 2, 88, 1, 2, 3, 4};
    const uint32_t *dispatch[] = {header, NULL, header + 4};
    assert(locate(header, header + 4, 1) == 0);
    assert(observe(dispatch, 0, 0x55) == 2);
    prepare_channel(header);
    wave_cursor[3] |= CURSOR_MIXED;
    wave_cursor[1] = 4800;
    expect_draws(draw, 1);
    wave_cursor[1] = 14400;
    expect_draws(draw, 1);
    wave_cursor[1] = UINT32_MAX;
    vehicle = 31;
    started = radio_on = true;
    station = entity_station = 777;
    track = 789;
    duration = 26;
    position = 1;
    expect_draws(draw, 1);
    duration = 350.202f;
    position = 30;
    expect_draws(draw, 1);
    expect_draws(draw, 1);
    wanted = 2;
    position = 345.6f;
    assert(observe(dispatch, 0, 0x55) == 2);
    prepare_channel(header);
    wave_cursor[1] = 4800;
    expect_draws(draw, 2);
    wave_cursor[1] = 14400;
    expect_draws(draw, 3);
    wave_cursor[1] = 24000;
    tick(NULL, 0.2);
    begin_frame(1920, 1080);
    hud(NULL, draw);
    end_frame(3, "build/audio-trace.bmp");
    law_vehicle = true;
    wave_cursor[1] = 33600;
    position += 0.1f;
    expect_draws(draw, 2);
    law_vehicle = false;
    wave_cursor[1] = UINT32_MAX;
    vehicle = station = track = 0;
    expect_held(draw, 1);
    speech_binding_test(draw);
    tagged_speech_test(draw, 1);
    wanted = 0;
    script_thread = true;
    receivers[0] = (TestReceiver){.station = 777, .distance = 4, .powered = true};
    track = 123;
    position = 3.5f;
    tick(NULL, 0.5);
    expect_draws(draw, 1);
    position += 0.1f;
    expect_draws(draw, 4);
    assert(volume_queries && requested_station == 777 && !open_sets);
    receivers[0].powered = script_thread = false;
    track = 0;
    expect_draws(draw, 1);
    stop(api);
    FreeLibrary(plugin);
    char text[98304];
    read_trace_file(L"build", text, sizeof text);
    assert(strstr(text, "stage=advanced stream=0000000f") && strstr(text, "state=no-station"));
    assert(strstr(text, "query=00000001 site=") && strstr(text, "fmt=000abb80") && strstr(text, "search=1"));
    assert(strstr(text, "match=empty-slot") && strstr(text, "match=unknown-bank") && strstr(text, "match=unknown-stem"));
    assert(strstr(text, "reason=no-incident") && strstr(text, "reason=playing"));
    assert(strstr(text, "program=ambiguous") && strstr(text, "state=gap") && strstr(text, "state=ready"));
    assert(strstr(text, "expected=024 drawn=024") && strstr(text, "stop t="));
    assert(strstr(text, "observers speechBinding=1 speechSelection=1 radioMeters=12 requireIncident=1 speechMix=1"));
    assert(strstr(text, "tagCount=2 tags=12345678,aabbccdd,00000000,00000000"));
    assert(strstr(text, "speechType=5 mode=2 audibility=1 phase=5 flags=00000012 modifiers=00000800 "
                        "allTypes=00000020 playingTypes=00000000 inclusiveTypes=00000020"));
    assert(strstr(text, "allTypes=00000020 playingTypes=00000020 inclusiveTypes=00000020"));
    assert(strstr(text, "channel=37 bank=8 index=1 voice=9a7458e0 partial=3e590fc0 context=062029f1 speechMs=41 "
                        "state=running posMs=150 fmt=001abb80 lpHz=3400 hpHz=300 lpQ=71 hpQ=71 sourceLp=4500 sourceHp=200 "
                        "sends=0001,0002,0003,0004 routing=12345678 modes=abcdef01"));
    assert(strstr(text, "speechMs=58 state=running") && strstr(text, "speechMs=58 state=detached"));
    assert(!strstr(text, "speechMs=60") && !strstr(text, "channel=37 bank=10"));
    unsigned mixes = 0;
    for (const char *line = text; (line = strstr(line, "\nmix t=")); ++line)
        ++mixes;
    assert(mixes == 7);
    assert(strstr(text, "stage=select serial=0000002a") && strstr(text, "take=2 candidate=16c9de6a"));
    assert(strstr(text, "stage=bind serial=0000002a") && strstr(text, "query=b6c9de6a bank=8 index=1 channel=37 verified=1"));
    assert(strstr(text, "serial=0000002a query=b6c9de6a candidate=0a8ac5ee source=game"));
    assert(strstr(text, "stream=0aaabbbb voice=9a7458e0") && strstr(text, "address=ffffffff cop=1"));
    assert(strstr(text, "type=4 flags=04030201 parentType=0 parentFlags=00000000 group=3"));
    assert(strstr(text, "cop=1 ambient=1 scripted=0") && strstr(text, "reason=field-speech"));
    assert(strstr(text, "reason=officer-channel"));
    assert(strstr(text, "state=held") && strstr(text, "roster=dispatch bound=1"));
    assert(strstr(text, "result=awaiting-output") && strstr(text, "reason=context-radio"));
    assert(strstr(text, "roster=nearby bound=1 role=5 channelOnly=1 radioTag=1"));
    assert(strstr(text, "reason=tag-radio") && strstr(text, "radioTag=0") && strstr(text, "radioTag=unknown"));
    assert(strstr(text, "result=playing role=officer-radio mixed=1"));
    assert(strstr(text, "meters=145.0 lane=0") && strstr(text, "dispatched=3 extra=1"));
    const char *police_car = strstr(text, "state=no-receiver");
    assert(police_car && strstr(police_car, "equipped=1 law=1") && strstr(police_car, "expected=004 drawn=004"));
    assert(strstr(text, "dispatchHoldMs=3500") && strstr(text, "result=invalid"));
    assert(strstr(text, "state=waiting-clock") && strstr(text, "state=song"));
    assert(strstr(text, "meters=4.00 power=1 station=00000309 tuned=00000000 volume=1.000"));
    puts("Verified audio trace, channel progress without player radio, unmatched resources, incident filtering and HUD");
}

static void plugin_test(void)
{
    HMODULE core = LoadLibraryW(L"build\\vise_core.dll");
    HMODULE plugin = LoadLibraryW(L"dist\\ViceSubNative.asi");
    assert(core && plugin);
    begin_frame = (void (*)(int, int))(void *)GetProcAddress(core, "begin_frame");
    end_frame = (void (*)(unsigned, const char *))(void *)GetProcAddress(core, "end_frame");
    draw_opacity = (float (*)(unsigned))(void *)GetProcAddress(core, "draw_opacity");
    draw_left = (int (*)(unsigned))(void *)GetProcAddress(core, "draw_left");
    right_gap = (int (*)(void))(void *)GetProcAddress(core, "right_gap");
    unsigned (*upload_count)(void) = (unsigned (*)(void))(void *)GetProcAddress(core, "upload_count");
    assert(begin_frame && end_frame && draw_opacity && draw_left && right_gap && upload_count);
    vise_plugin_entry_fn init = (vise_plugin_entry_fn)(void *)GetProcAddress(plugin, "vise_plugin_init");
    vise_plugin_shutdown_fn stop = (vise_plugin_shutdown_fn)(void *)GetProcAddress(plugin, "vise_plugin_shutdown");
    void (*set_bridge_size)(uint32_t) = (void (*)(uint32_t))(void *)GetProcAddress(core, "set_bridge_size");
    assert(init && stop && set_bridge_size);
    vise_host_api_v1 api = {.size = sizeof api, .abi_major = VISE_ABI_MAJOR, .abi_minor = VISE_ABI_MINOR,
        .log = output, .register_tick = on_tick, .unregister_tick = off_tick,
        .register_hud = on_hud, .unregister_hud = off_hud,
        .register_key = on_key, .unregister_key = off_key,
        .target_image = image, .register_hook = hook, .unregister_hook = unhook, .invoke_native = invoke};
    vise_plugin_info_v1 info = {0};
    assert(init(NULL, &info) == VISE_ERR_ABI_MISMATCH);
    assert(init(&api, NULL) == VISE_ERR_ABI_MISMATCH);
    vise_host_api_v1 invalid = api;
    invalid.size--;
    assert(init(&invalid, &info) == VISE_ERR_ABI_MISMATCH);
    invalid = api;
    invalid.abi_minor = VISE_ABI_MINOR - 1;
    assert(init(&invalid, &info) == VISE_ERR_ABI_MISMATCH);
    invalid = api;
    invalid.abi_major = 2;
    assert(init(&invalid, &info) == VISE_ERR_ABI_MISMATCH);
    invalid = api;
    invalid.unregister_hud = NULL;
    assert(init(&invalid, &info) == VISE_ERR_ABI_MISMATCH);
    set_bridge_size(200);
    assert(init(&api, &info) == VISE_ERR_NOT_SUPPORTED);
    set_bridge_size(240);
    image_size = 0xb06e000;
    assert(init(&api, &info) == VISE_ERR_NOT_SUPPORTED);
    image_size = 0xb073000;
    image_timestamp++;
    assert(init(&api, &info) == VISE_ERR_NOT_SUPPORTED);
    image_timestamp--;
    assert(!observe && !locate && !current);
    image_size = 0xb06d000;
    assert(init(&api, &info) == VISE_OK);
    assert(info.abi_major == VISE_ABI_MAJOR && info.abi_minor == VISE_ABI_MINOR);
    assert(info.name.len == strlen(info.name.data) && info.author.len == strlen(info.author.data));
    assert(info.version.len == sizeof VSN_VERSION - 1 && !strcmp(info.version.data, VSN_VERSION));
    uint32_t header[] = {0x54414441, 0xff020001, 2, 88, 1, 2, 3, 4};
    const uint32_t *object[] = {header, NULL, header + 4};
    assert(observe(object, 0, 0x55) == 2);
    assert(observe(object, 1, 0x5eb5e655) == 2);
    vise_draw_api_v1 draw = {.size = sizeof draw, .viewport_width = 1920, .viewport_height = 1080};
    draw.draw_rect = (void *)GetProcAddress(core, "paint_rect");
    draw.draw_rect_outline = (void *)GetProcAddress(core, "outline");
    assert(draw.draw_rect && draw.draw_rect_outline);
    expect_draws(&draw, 0);
    distance = 12;
    expect_draws(&draw, 1);
    vise_draw_api_v1 truncated = draw;
    truncated.size--;
    begin_frame(1920, 1080);
    hud(NULL, NULL);
    hud(NULL, &truncated);
    end_frame(0, NULL);
    begin_frame(1920, 1080);
    hud(NULL, &draw);
    end_frame(1, NULL);
    distance = 12.1f;
    expect_draws(&draw, 0);
    distance = 2;
    wrong_voice = true;
    expect_draws(&draw, 0);
    wrong_voice = false;
    expect_draws(&draw, 0);
    expect_draws(&draw, 1);
    talking = false;
    expect_draws(&draw, 0);
    vehicle = 31;
    radio_on = started = true;
    station = entity_station = 777;
    track = 789;
    duration = 350.202f;
    position = 345.6f;
    expect_draws(&draw, 0);
    expect_draws(&draw, 1);
    radio_on = started = false;
    position += 0.2f;
    expect_draws(&draw, 0);
    position += 0.2f;
    expect_draws(&draw, 0);
    radio_on = started = true;
    expect_draws(&draw, 0);
    expect_draws(&draw, 1);
    vehicle = 41;
    expect_draws(&draw, 0);
    expect_draws(&draw, 1);
    station = entity_station = 888;
    expect_draws(&draw, 0);
    expect_draws(&draw, 0);
    station = entity_station = 777;
    track = 123;
    position = 3.5f;
    expect_draws(&draw, 3);
    radio_on = false;
    position = 4.3f;
    expect_draws(&draw, 0);
    position = 6.4f;
    expect_draws(&draw, 0);
    radio_on = true;
    started = false;
    expect_draws(&draw, 0);
    started = true;
    position = 3.5f;
    expect_draws(&draw, 3);
    failed_time = true;
    expect_draws(&draw, 0);
    failed_time = false;
    expect_draws(&draw, 3);
    retuning = true;
    expect_draws(&draw, 0);
    retuning = false;
    entity_station = 888;
    expect_draws(&draw, 0);
    entity_station = station;
    expect_draws(&draw, 3);
    vehicle = 0;
    expect_draws(&draw, 0);
    expect_draws(&draw, 0);
    station = 200;
    track = 999;
    position = 32;
    duration = 612.349f;
    expect_draws(&draw, 0);
    expect_draws(&draw, 1);
    station = track = 0;
    expect_draws(&draw, 0);
    receiver_test(&draw);
    wanted = 2;
    assert(locate(header, header + 4, 1) == 0);
    assert(locate(header, header + 4, 1) == 0);
    assert(observe(object, 0, 0x55) == 2);
    assert(locate(header, header + 4, 1) == 0);
    prepare_channel(header);
    expect_draws(&draw, 0);
    expect_draws(&draw, 0);
    assert(!estimated_lines && !cursor_lines);
    prepare_channel(header + 1);
    wave_cursor[1] = 9600;
    expect_draws(&draw, 0);
    assert(!linked_lines);
    uint32_t moved[8];
    memcpy(moved, header, sizeof moved);
    prepare_channel(moved);
    wave_cursor[1] = 19200;
    memcpy(wave_objects[38], wave_objects[37], sizeof wave_objects[37]);
    memcpy(wave_cursor + 4, wave_cursor, 4 * sizeof *wave_cursor);
    audio_memory[37 / 32] |= 1u << (38 % 32);
    expect_draws(&draw, 0);
    assert(!linked_lines);
    wave_cursor[5] = UINT32_MAX;
    wave_cursor[1] = 28800;
    expect_draws(&draw, 0);
    assert(linked_lines == 1);
    wave_cursor[1] = 38400;
    expect_draws(&draw, 1);
    assert(!estimated_lines && cursor_lines == 1);
    wave_cursor[1] = UINT32_MAX;
    expect_held(&draw, 0);
    for (unsigned repeat = 0; repeat < 3; ++repeat)
        assert(locate(header, header + 4, 1) == 0);
    assert(observe(object, 0, 0x55) == 2);
    prepare_wave(header);
    expect_draws(&draw, 0);
    tick(NULL, 2.8);
    expect_draws(&draw, 0);
    wave_cursor[3] &= ~(1u << 19);
    wave_cursor[1] = 2000;
    expect_draws(&draw, 0);
    wave_cursor[1] = 3000;
    expect_draws(&draw, 0);
    wave_cursor[3] |= 1u << 19;
    wave_cursor[1] = 4800;
    expect_draws(&draw, 0);
    wave_cursor[1] = 14400;
    expect_draws(&draw, 1);
    station = entity_station = 777;
    vehicle = 31;
    track = 123;
    position = 3.5f;
    unsigned before = dialogue_changes;
    talking = other_talking = true;
    wave_cursor[1] += 9600;
    expect_draws(&draw, 4);
    distance = 6;
    other_distance = 1.5f;
    wave_cursor[1] += 9600;
    expect_draws(&draw, 6);
    int resolutions[][2] = {{1280, 720}, {1280, 1024}, {3440, 1440}, {3840, 2160}, {1920, 1080}};
    for (unsigned index = 0; index < sizeof resolutions / sizeof *resolutions; ++index) {
        draw.viewport_width = (float)resolutions[index][0];
        draw.viewport_height = (float)resolutions[index][1];
        begin_frame((int)draw.viewport_width, (int)draw.viewport_height);
        hud(NULL, &draw);
        end_frame(6, NULL);
    }
    radio_on = started = false;
    wave_cursor[1] += 9600;
    expect_draws(&draw, 3);
    talking = false;
    wave_cursor[1] += 9600;
    expect_draws(&draw, 2);
    assert(dialogue_changes == before + 2);
    other_talking = false;
    wave_objects[37][0x6a] = 1;
    wave_cursor[1] += 9600;
    expect_held(&draw, 0);
    prepare_wave(header);
    wave_cursor[1] = 4800;
    expect_draws(&draw, 0);
    wave_cursor[1] = 14400;
    expect_draws(&draw, 1);
    wave_cursor[1] = UINT32_MAX;
    expect_held(&draw, 0);
    prepare_wave(header);
    wave_cursor[1] = 4800;
    expect_draws(&draw, 0);
    wave_cursor[1] = 14400;
    expect_draws(&draw, 1);
    audio_memory[37 / 32] = 0;
    expect_held(&draw, 0);
    speaker_test(&draw);
    officer_test(&draw);
    tagged_speech_test(&draw, 0);
    for (unsigned code = VK_F1; code <= VK_F24; ++code) {
        key(NULL, code, 1, 0);
        expect_draws(&draw, 0);
    }
    vehicle = 31;
    station = entity_station = 777;
    radio_on = started = true;
    track = 123;
    position = 3.5f;
    expect_draws(&draw, 3);
    unsigned uploads = upload_count();
    for (unsigned code = VK_F1; code <= VK_F24; ++code) {
        key(NULL, code, 1, 0);
        expect_draws(&draw, 3);
        assert(upload_count() == uploads);
    }
    puts("Function keys F1-F24 ignored with and without active lyrics");
    radio_on = started = false;
    expect_draws(&draw, 0);
    unregistered_tick = unregistered_hud = unregistered_key = unregistered_hooks = 0;
    stop(&api);
    assert(unregistered_tick == 1 && unregistered_hud == 1 && unregistered_key == 1 && unregistered_hooks == 5);
    FreeLibrary(plugin);
    skip_binding = true;
    plugin = LoadLibraryW(L"dist\\ViceSubNative.asi");
    assert(plugin);
    init = (vise_plugin_entry_fn)(void *)GetProcAddress(plugin, "vise_plugin_init");
    stop = (vise_plugin_shutdown_fn)(void *)GetProcAddress(plugin, "vise_plugin_shutdown");
    set_bridge_size(208);
    assert(init && stop && init(&api, &info) == VISE_OK);
    assert(info.abi_major == VISE_ABI_MAJOR && info.abi_minor == VISE_ABI_MINOR);
    assert(locate(header, header + 4, 2) == 1);
    assert(locate(header, header + 4, 2) == 1);
    assert(observe(object, 1, 0x55) == 2);
    expect_draws(&draw, 0);
    tick(NULL, 3.5);
    expect_draws(&draw, 0);
    prepare_channel(header);
    wave_objects[37][0x6a] = 1;
    wave_cursor[1] = 4800;
    expect_draws(&draw, 0);
    wave_cursor[1] = 14400;
    expect_draws(&draw, 1);
    assert(!estimated_lines);
    wanted = 0;
    wave_cursor[1] = 19200;
    expect_draws(&draw, 1);
    wave_cursor[1] = UINT32_MAX;
    expect_held(&draw, 0);
    unregistered_tick = unregistered_hud = unregistered_key = unregistered_hooks = 0;
    stop(&api);
    assert(unregistered_tick == 1 && unregistered_hud == 1 && unregistered_key == 1 && unregistered_hooks == 3);
    FreeLibrary(plugin);
    skip_binding = false;
    assert(!select_speech && !update_speech);
    image_size = 0xb073000;
    trace_test(&api, &draw);
    image_size = 0xb06d000;
    editor_test(&draw);
    stack_test(&draw);
    FreeLibrary(core);
}

static uint32_t cursors[1280];
static uint32_t cursor_format;

static unsigned dispatch_count(void)
{
    unsigned count = 0;
    for (unsigned slot = 0; slot < DISPATCH_ROWS; ++slot)
        count += player.dispatch[slot].sample.id != 0;
    return count;
}

static enum CursorState read_cursor(const Request *request, CursorSample *sample)
{
    assert(request->stage == BOUND && request->channel < sizeof cursors / sizeof *cursors);
    sample->position = cursors[request->channel];
    sample->format = cursor_format;
    if (sample->position == UINT32_MAX)
        return CURSOR_FINISHED;
    return sample->position ? CURSOR_RUNNING : CURSOR_IDLE;
}

static bool pool_readable;
static unsigned scanned;

static bool find_test_channels(Request **requests, unsigned length)
{
    scanned = length;
    if (!pool_readable)
        return false;
    for (unsigned index = 0; index < length; ++index) {
        Request *request = requests[index];
        assert(request->stage == DATA && request->channel < 4);
        if (cursors[request->channel] && cursors[request->channel] != UINT32_MAX)
            request->stage = BOUND;
    }
    return true;
}

static void dispatch_test(void)
{
    Signals signals = {.find_channels = find_test_channels};
    const unsigned slots[] = {0, 1, 6, 7};
    pool_readable = true;
    for (unsigned index = 0; index < 4; ++index) {
        Request request = {.stage = DATA, .address = catalog.slots[slots[index]].address, .channel = index};
        signals_receive(&signals, &catalog, request, 1000, NULL);
    }
    player.now = 3000;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(scanned == 4 && signals.count == 4 && !dispatch_count());
    cursors[0] = 100;
    cursors[1] = 50;
    cursors[2] = 10;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(scanned == 4 && !dispatch_count());
    cursors[0] = 2200;
    cursors[1] = 100;
    cursors[2] = 150;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(scanned == 1 && dispatch_count() == 3 && signals.plays == 3 && !signals.estimates);
    Frame frame = playback_frame(&player, BILINGUAL);
    assert(!strcmp(frame.lines[DISPATCH].zh, "第二句"));
    assert(!strcmp(frame.lines[DISPATCH + 1].zh, "收到"));
    assert(!strcmp(frame.lines[DISPATCH + 2].zh, "空中支援"));
    assert(frame.dispatch_ids[0] < frame.dispatch_ids[1] && frame.dispatch_ids[1] < frame.dispatch_ids[2]);
    cursors[3] = 40;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(dispatch_count() == 3 && signals.plays == 3);
    cursors[3] = 90;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(dispatch_count() == 3 && signals.plays == 4);
    Frame replaced = playback_frame(&player, BILINGUAL);
    assert(!strcmp(replaced.lines[DISPATCH].zh, "正在返航"));
    assert(replaced.dispatch_ids[0] > frame.dispatch_ids[2] && replaced.dispatch_ids[1] == frame.dispatch_ids[1] &&
           replaced.dispatch_ids[2] == frame.dispatch_ids[2]);
    cursors[0] = 2350;
    cursors[3] = UINT32_MAX;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(dispatch_count() == 2 && !player.dispatch[0].sample.id);
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    memset(cursors, 0, sizeof cursors);
    Request request = {.address = catalog.slots[0].address};
    signals_receive(&signals, &catalog, request, 4000, NULL);
    signals_receive(&signals, &catalog, request, 4010, NULL);
    request.stage = DATA;
    signals_receive(&signals, &catalog, request, 4020, NULL);
    player.now = 4500;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count() && signals.count == 1 && !signals.estimates);
    player.now = 19020;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count() && !signals.count && signals.expired == 1);
    pool_readable = false;
    request.stage = LOOKUP;
    signals_receive(&signals, &catalog, request, 20000, NULL);
    signals_receive(&signals, &catalog, request, 20010, NULL);
    request.stage = DATA;
    signals_receive(&signals, &catalog, request, 20020, NULL);
    for (player.now = 20020; player.now < 20370; player.now += 50) {
        signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
        assert(!dispatch_count());
    }
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(dispatch_count() == 1 && signals.estimates == 1);
    pool_readable = true;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count());
    player.now += 15000;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count);
}

static void incident_timing_test(void)
{
    Signals signals = {.find_channels = find_test_channels};
    Request request = {.address = catalog.slots[0].address, .stage = DATA};
    pool_readable = true;
    cursors[0] = 0;
    signals_receive(&signals, &catalog, request, 1000, NULL);
    player.now = 1200;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(signals.count == 1 && !dispatch_count());
    cursors[0] = 20;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(signals.dispatch[0].sampled && !dispatch_count());
    cursors[0] = 70;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(signals.plays == 1 && dispatch_count() == 1 && !signals.estimates);
    uint64_t id = player.dispatch[0].sample.id;
    cursors[0] = 2225;
    player.now += 2155;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(dispatch_count() == 1 && player.dispatch[0].sample.id == id);
    assert(player.dispatch[0].sample.position == 2225 && signals.plays == 1);
    cursors[0] = UINT32_MAX;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    signals_receive(&signals, &catalog, request, player.now, NULL);
    cursors[0] = 20;
    player.now += 100;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    cursors[0] = 70;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count() && signals.plays == 1);
    signals.allow_unflagged = true;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    cursors[0] = 20;
    player.now += 100;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!dispatch_count());
    cursors[0] = 70;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(dispatch_count() == 1 && signals.plays == 2 && !signals.estimates);
    cursors[0] = UINT32_MAX;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    cursors[0] = 0;
}

static void incident_end_test(void)
{
    Signals signals = {0};
    Request center = {.address = catalog.slots[0].address, .stage = BOUND};
    Request another = {.address = catalog.slots[6].address, .stage = BOUND, .channel = 1};
    Request air = {.address = catalog.slots[1].address, .stage = BOUND, .channel = 2};
    for (unsigned repeat = 0; repeat < 7; ++repeat) {
        player.now = 10 + repeat * 6000;
        signals_receive(&signals, &catalog, center, player.now, NULL);
        cursors[0] = 20;
        signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
        player.now += 100;
        cursors[0] = 120;
        signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
        assert(!signals.count && !signals.plays && !dispatch_count());
    }
    player.now = 40000;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    player.now += 60;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    signals_receive(&signals, &catalog, air, player.now, NULL);
    signals_receive(&signals, &catalog, center, player.now, NULL);
    signals_receive(&signals, &catalog, another, player.now, NULL);
    player.delay = 900;
    player.now += 230;
    cursors[0] = cursors[1] = cursors[2] = 35;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!dispatch_count() && signals.count == 3);
    player.now += 34;
    cursors[0] = cursors[1] = cursors[2] = 69;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!dispatch_count() && signals.count == 1 && signals.dispatch[0].closing);
    for (unsigned interval = 0; interval < 10; ++interval) {
        player.now += 100;
        cursors[0] += 100;
        signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    }
    assert(signals.plays == 1 && dispatch_count() == 1 && player.dispatch[0].sample.address == center.address);
    player.delay = 0;
    cursors[0] = UINT32_MAX;
    player.now += 100;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    player.now += 700;
    signals_receive(&signals, &catalog, center, player.now, NULL);
    cursors[0] = 35;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    player.now += 51;
    cursors[0] = 86;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count() && signals.plays == 1 && !signals.estimates);
    cursors[0] = cursors[1] = cursors[2] = 0;
    puts("Verified idle dispatch suppression and single closing call after an active incident");
}

static void output_gate_test(void)
{
    Signals signals = {0};
    Request center = {.address = catalog.slots[0].address, .stage = BOUND};
    player.now = 2000;
    cursor_format = 0x00097d00 | CURSOR_MIXED;
    signals_receive(&signals, &catalog, center, player.now, NULL);
    cursors[0] = 12;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    player.now += 11;
    cursors[0] = 23;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !signals.plays && !dispatch_count());
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    cursor_format = 0x00097d00;
    signals_receive(&signals, &catalog, center, player.now, NULL);
    for (unsigned step = 1; step <= 6; ++step) {
        if (step == 4) {
            player.now += 20;
            cursors[0] = cursor_format = 0;
            signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
            assert(signals.count == 1 && signals.dispatch[0].waiting_mix && !dispatch_count());
            cursor_format = 0x00097d00;
        }
        player.now += 100;
        cursors[0] = step * 100;
        if (step == 3 || step >= 5)
            cursor_format |= CURSOR_MIXED;
        else
            cursor_format &= ~CURSOR_MIXED;
        signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
        assert(dispatch_count() == (step == 6) && signals.count == 1);
    }
    assert(signals.plays == 1 && !signals.estimates && player.dispatch[0].sample.position == 600);
    assert(signals.dispatch[0].closing && !signals.last_incident);
    cursors[0] = UINT32_MAX;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!dispatch_count() && !signals.count);
    Request officer = {.address = catalog.slots[3].address, .stage = BOUND};
    signals_receive(&signals, &catalog, officer, player.now, NULL);
    cursor_format = 0x0009bb80;
    for (unsigned step = 1; step <= 4; ++step) {
        player.now += 100;
        cursors[0] = step * 100;
        signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
        assert(!dispatch_count());
    }
    assert(signals.count && signals.dispatch[0].waiting_mix);
    cursors[0] = UINT32_MAX;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && signals.plays == 1);
    cursors[0] = cursor_format = 0;
    puts("Verified background dispatch suppression and mixed closing call after an incident");
}

static void dispatch_history_test(void)
{
    const unsigned slots[] = {0, 3, 1, 6};
    player.dispatch_hold = 3500;
    player.now = 10000;
    for (unsigned index = 0; index < 4; ++index) {
        DispatchSample sample = {.id = index + 1, .address = catalog.slots[slots[index]].address, .position = 200};
        playback_dispatch(&player, &catalog, &sample, 1);
        Frame frame = playback_frame(&player, BILINGUAL);
        unsigned slot = index % DISPATCH_ROWS;
        assert(dispatch_count() == 1 && frame.dispatch_ids[slot] == sample.id && frame.lines[DISPATCH + slot].alpha == 1);
        if (index == 2) {
            assert(frame.dispatch_ids[0] == 1 && frame.dispatch_ids[1] == 2 && frame.dispatch_ids[2] == 3);
            assert(frame.lines[DISPATCH].alpha > 0.5f && frame.lines[DISPATCH].alpha < 1);
            assert(frame.lines[DISPATCH + 1].kind == OFFICER && frame.lines[DISPATCH + 2].kind == HELI);
        }
        if (index == 3)
            assert(frame.dispatch_ids[0] == 4 && frame.dispatch_ids[1] == 2 && frame.dispatch_ids[2] == 3);
        player.now += 100;
        playback_dispatch(&player, &catalog, NULL, 0);
        assert(!dispatch_count() && playback_frame(&player, CHINESE).dispatch_ids[slot] == sample.id);
        player.now += 900;
    }
    player.field_count = 1;
    player.field_speech[0] = (FieldSpeech){.address = catalog.slots[3].address};
    playback_dispatch(&player, &catalog, NULL, 0);
    player.field_count = 0;
    Frame frame = playback_frame(&player, CHINESE);
    assert(frame.dispatch_ids[0] == 4 && !frame.dispatch_ids[1] && frame.dispatch_ids[2] == 3);
    player.now = 16400;
    frame = playback_frame(&player, CHINESE);
    assert(!frame.dispatch_ids[2] && frame.lines[DISPATCH].alpha > 0 && frame.lines[DISPATCH].alpha < 0.5f);
    player.now = 16500;
    playback_dispatch(&player, &catalog, NULL, 0);
    frame = playback_frame(&player, CHINESE);
    for (unsigned slot = 0; slot < DISPATCH_ROWS; ++slot)
        assert(!frame.dispatch_ids[slot] && !frame.lines[DISPATCH + slot].alpha);
    DispatchSample sample = {.id = 5, .address = catalog.slots[0].address, .position = 1950};
    playback_dispatch(&player, &catalog, &sample, 1);
    assert(playback_frame(&player, CHINESE).lines[DISPATCH].alpha == 1);
    sample.position = 2000;
    player.now += 50;
    playback_dispatch(&player, &catalog, &sample, 1);
    playback_dispatch(&player, &catalog, NULL, 0);
    assert(!playback_frame(&player, CHINESE).dispatch_ids[0]);
    player.dispatch_hold = 0;
    sample.position = 3950;
    playback_dispatch(&player, &catalog, &sample, 1);
    assert(playback_frame(&player, CHINESE).lines[DISPATCH].alpha == 0.5f);
    playback_dispatch(&player, &catalog, NULL, 0);
    assert(!playback_frame(&player, CHINESE).dispatch_ids[0]);
    puts("Verified three successive calls, fourth replacement, field correction and timed expiry");
}

static enum CursorState read_detached(const Request *request, CursorSample *sample)
{
    assert(request->stage == BOUND && request->channel == 0 && !sample->position);
    return CURSOR_DETACHED;
}

static void binding_recovery_test(void)
{
    Signals signals = {.find_channels = find_test_channels};
    Request request = {.stage = BOUND, .address = catalog.slots[0].address, .channel = 0};
    pool_readable = true;
    player.now = 1000;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    signals_dispatch(&signals, &player, &catalog, true, read_detached, NULL);
    assert(signals.count == 1 && signals.dispatch[0].request.stage == BOUND);
    player.now += 40;
    signals_dispatch(&signals, &player, &catalog, true, read_detached, NULL);
    assert(signals.count == 1 && signals.dispatch[0].request.stage == DATA);
    cursors[0] = 12;
    player.now += 40;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(signals.dispatch[0].sampled && !dispatch_count());
    request.channel = 1;
    player.now += 40;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    cursors[1] = 55;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(signals.count == 1 && !dispatch_count() && !signals.dispatch[0].linked);
    player.now += 40;
    cursors[1] = 95;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(dispatch_count() == 1 && player.dispatch[0].sample.position == 95 && !signals.estimates);
    player.now += 40;
    cursors[1] = UINT32_MAX;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    cursors[0] = cursors[1] = 0;
}

static void officer_channel_test(void)
{
    Signals signals = {.find_channels = find_test_channels, .allow_unflagged = true};
    Request request = {.offset = 8192, .stream = 0x16c9de6a, .index = 1, .stage = DATA,
                       .address = catalog.slots[3].address};
    player.now = 1000;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    pool_readable = false;
    for (unsigned repeat = 0; repeat < 5; ++repeat) {
        player.now += 100;
        signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
        assert(!dispatch_count() && !signals.estimates);
    }
    pool_readable = true;
    cursors[0] = 95;
    player.now += 1300;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    cursors[0] = 196;
    player.now += 101;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count());
    cursors[0] = 266;
    player.now += 70;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(dispatch_count() == 1 && signals.plays == 1 && !signals.estimates);
    Frame frame = playback_frame(&player, BILINGUAL);
    assert(frame.lines[DISPATCH].kind == OFFICER && !strcmp(frame.lines[DISPATCH].zh, "等等"));
    assert(!frame.lines[DISPATCH].speaker && player.dispatch[0].sample.position == 266);
    player.field_speech[0] = (FieldSpeech){.address = request.address};
    player.field_count = 1;
    player.now += 70;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    signals_receive(&signals, &catalog, request, player.now, NULL);
    player.now += 200;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    player.field_count = 0;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    player.now += 200;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    cursors[0] = 485;
    player.now += 200;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count() && signals.plays == 1);
    request.stage = BOUND;
    signals.find_channels = NULL;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    assert(signals.count == 1);
    player.now += 100;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count());
    request.voice = 0x9a7458e0;
    request.query_hash = 0xb6c9de6a;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    assert(signals.count == 1 && signals.dispatch[0].sampled && signals.dispatch[0].request.voice == request.voice);
    cursors[0] += 100;
    player.now += 100;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(dispatch_count() == 1 && signals.plays == 2);
    player.enabled &= ~(1u << OFFICER);
    player.now += 100;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count() && !signals.count);
    player.enabled = UINT32_MAX;
    cursors[0] = 0;
}

static void field_identity_test(void)
{
    uint32_t address = catalog.slots[3].address;
    player.field_count = 3;
    player.field_speech[0] = (FieldSpeech){.address = address, .voice = 11, .waiting = true};
    player.field_speech[1] = (FieldSpeech){.address = address, .voice = 22};
    player.field_speech[2] = (FieldSpeech){.address = address, .voice = 33, .waiting = true};
    assert(playback_field(&player, address, 11) == &player.field_speech[0]);
    assert(playback_field(&player, address, 22) == &player.field_speech[1]);
    assert(playback_field(&player, address, 0) == &player.field_speech[1]);
    assert(!playback_field(&player, address, 44));
    assert(!playback_field(&player, catalog.slots[0].address, 11));
    player.field_count = 0;
    puts("Verified same recording across voices and active field speech before pending speakers");
}

static void officer_context_test(void)
{
    SpeechDetails details = {.tags = {0, UINT32_MAX, 0x46fe912e, 0xb6435a42}};
    assert(signals_route(&details) == ROUTE_UNKNOWN);
    details.tag_count = 2;
    assert(signals_route(&details) == ROUTE_UNKNOWN);
    details.tag_count = 3;
    assert(signals_route(&details) == ROUTE_FIELD);
    details.tag_count = 4;
    assert(signals_route(&details) == ROUTE_RADIO);
    details.tag_count = 5;
    assert(signals_route(&details) == ROUTE_UNKNOWN);
    assert(signals_role(OFFICER, ROUTE_RADIO, 0x46fe912e, false) == OFFICER_RADIO);
    assert(signals_role(OFFICER, ROUTE_RADIO, 0x5cbf3999, true) == OFFICER_RADIO);
    assert(signals_role(OFFICER, ROUTE_FIELD, 0x46fe912e, true) == OFFICER);
    assert(signals_role(OFFICER_RADIO, ROUTE_FIELD, 0x2aafd627, true) == OFFICER);
    assert(signals_role(NPC, ROUTE_RADIO, 0x46fe912e, false) == NPC);
    assert(signals_role(CENTRAL, ROUTE_FIELD, 0x46fe912e, true) == CENTRAL);
    assert(signals_role(OFFICER, ROUTE_UNKNOWN, 0x322c9088, false) == OFFICER_RADIO);
    assert(signals_role(OFFICER, ROUTE_UNKNOWN, 0x2aafd627, false) == OFFICER_RADIO);
    assert(signals_role(OFFICER, ROUTE_UNKNOWN, 0x46fe912e, false) == OFFICER);
    assert(signals_role(OFFICER, ROUTE_UNKNOWN, 0x08c14493, false) == OFFICER);
    assert(signals_role(OFFICER, ROUTE_UNKNOWN, 0x46fe912e, true) == OFFICER_RADIO);
    assert(signals_role(OFFICER, ROUTE_UNKNOWN, 0x08c14493, true) == OFFICER_RADIO);
    assert(signals_role(OFFICER, ROUTE_UNKNOWN, 0xea2f6186, true) == OFFICER);
    assert(signals_role(NPC, ROUTE_UNKNOWN, 0x322c9088, true) == NPC);
    Signals signals = {.find_channels = find_test_channels};
    Request field = {.stage = DATA, .address = catalog.slots[3].address, .stream = 0x16c9de6a, .index = 1};
    player.now = 1000;
    player.dispatch_hold = 3500;
    signals_receive(&signals, &catalog, field, player.now, NULL);
    field.stage = BOUND;
    signals_receive(&signals, &catalog, field, player.now, NULL);
    field.voice = 0x9a7458e0;
    field.context = 0x322c9088;
    field.query_hash = 0xb6c9de6a;
    signals_receive(&signals, &catalog, field, player.now, NULL);
    assert(signals.count == 1 && signals.dispatch[0].kind == OFFICER_RADIO);
    cursor_format = 0x0019bb80;
    cursors[0] = 110;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!dispatch_count() && signals.dispatch[0].sampled);
    field.context = 0x46fe912e;
    player.now += 90;
    signals_receive(&signals, &catalog, field, player.now, NULL);
    assert(signals.count == 1 && signals.dispatch[0].kind == OFFICER && !signals.dispatch[0].sampled);
    Request call = field;
    call.voice = 0x1472cd9f;
    call.channel = 1;
    signals_receive(&signals, &catalog, call, player.now, NULL);
    assert(signals.count == 2);
    player.call_count = player.field_count = 1;
    player.calls[0] = (OfficerCall){.id = ++player.next_dispatch, .start = player.now, .address = call.address,
                                    .voice = call.voice, .tracked = true, .speaker = 'C'};
    player.field_speech[0] = (FieldSpeech){.address = field.address, .voice = field.voice, .waiting = true};
    for (unsigned step = 1; step <= 4; ++step) {
        player.now += 100;
        cursors[0] = cursors[1] = step * 100;
        if (step == 2)
            cursor_format &= ~CURSOR_MIXED;
        else
            cursor_format |= CURSOR_MIXED;
        signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
        assert(signals.count == 2 && signals.dispatch[0].kind == OFFICER &&
               signals.dispatch[1].kind == OFFICER_RADIO);
        assert(dispatch_count() == (step == 4));
    }
    assert(signals_output(signals.dispatch, player.now) && !signals_output(signals.dispatch, player.now + 180));
    assert(player.dispatch[0].sample.speaker == 'C' && player.dispatch[0].sample.voice == call.voice);
    player.call_count = 0;
    player.field_speech[0].waiting = false;
    cursors[1] = UINT32_MAX;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count() && signals.plays == 1);
    assert(playback_frame(&player, CHINESE).lines[DISPATCH].speaker == 'C');
    player.field_speech[0].voice = call.voice;
    playback_dispatch(&player, &catalog, NULL, 0);
    assert(!playback_frame(&player, CHINESE).lines[DISPATCH].alpha);
    player.field_count = player.dispatch_hold = 0;
    cursors[0] = cursors[1] = cursor_format = 0;
    puts("Verified context changes, distinct field and radio voices, mixed output and retained speaker identity");
}

static void officer_radio_test(void)
{
    Signals signals = {.find_channels = find_test_channels};
    const Entry *entry = catalog_speech(&catalog, 0x9a7458e0, 0x1ee1b464);
    assert(entry == catalog.slots + 5 && entry->key >> 29 == OFFICER_RADIO);
    assert(!playback_voice(&player, &catalog, PRIMARY, entry->address, 0, OFFICER_RADIO));
    Request request = {.address = entry->address};
    player.now = 100;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    signals_receive(&signals, &catalog, request, player.now, NULL);
    request.stage = DATA;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    pool_readable = false;
    for (unsigned repeat = 0; repeat < 6; ++repeat) {
        player.now += 100;
        signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
        assert(!dispatch_count() && !signals.estimates);
    }
    player.call_count = 1;
    player.calls[0] = (OfficerCall){.id = ++player.next_dispatch, .start = player.now,
                                   .address = entry->address, .speaker = 'C'};
    player.delay = 100;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!dispatch_count());
    player.now += 200;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    Frame frame = playback_frame(&player, BILINGUAL);
    assert(dispatch_count() == 1 && frame.lines[DISPATCH].speaker == 'C');
    assert(frame.lines[DISPATCH].kind == OFFICER_RADIO && !strcmp(frame.lines[DISPATCH].zh, "呼叫调度中心"));
    assert(!frame.lines[PRIMARY].alpha && !frame.lines[SECONDARY].alpha);
    pool_readable = true;
    cursors[0] = 260;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.plays && dispatch_count() == 1 && !player.calls[0].tracked);
    cursors[0] = 310;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(signals.plays == 1 && dispatch_count() == 1 && player.calls[0].tracked);
    assert(player.dispatch[0].sample.id == frame.dispatch_ids[0] && player.dispatch[0].sample.position == 210);
    assert(player.dispatch[0].sample.speaker == 'C');
    cursors[0] = UINT32_MAX;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!dispatch_count() && !signals.count);
    player.call_count = 0;
    player.delay = 0;
    signals_receive(&signals, &catalog, request, player.now, NULL);
    cursors[0] = 120;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!dispatch_count());
    cursors[0] = 170;
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(dispatch_count() == 1 && !player.dispatch[0].sample.speaker);
    player.enabled &= ~(1u << OFFICER_RADIO);
    player.now += 50;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    player.enabled = UINT32_MAX;
    cursors[0] = 0;
}

static void fallback_test(void)
{
    Signals signals = {0};
    Request first = {.address = catalog.slots[0].address}, second = {.address = catalog.slots[1].address};
    Request data = {.address = first.address, .stage = DATA};
    signals_receive(&signals, &catalog, data, 0, NULL);
    assert(!signals.count);
    signals_receive(&signals, &catalog, first, 10, NULL);
    signals_receive(&signals, &catalog, data, 20, NULL);
    player.now = 100;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    signals_receive(&signals, &catalog, first, 110, NULL);
    signals_receive(&signals, &catalog, data, 500, NULL);
    assert(!signals.count);
    signals_receive(&signals, &catalog, first, 600, NULL);
    signals_receive(&signals, &catalog, data, 630, NULL);
    signals_receive(&signals, &catalog, first, 650, NULL);
    player.now = 705;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    signals_receive(&signals, &catalog, first, 1000, NULL);
    signals_receive(&signals, &catalog, second, 1000, NULL);
    signals_receive(&signals, &catalog, second, 1030, NULL);
    signals_receive(&signals, &catalog, (Request){.address = second.address, .stage = DATA}, 1046, NULL);
    signals_receive(&signals, &catalog, data, 1046, NULL);
    signals_receive(&signals, &catalog, data, 1046, NULL);
    signals_receive(&signals, &catalog, first, 1070, NULL);
    player.now = 1100;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(signals.count == 2 && !dispatch_count());
    player.delay = 120;
    player.now = 1120;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count());
    player.now = 1300;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(player.dispatch[0].sample.address == first.address && player.dispatch[0].sample.position == 134);
    assert(!strcmp(playback_frame(&player, BILINGUAL).lines[DISPATCH].zh, "第一句"));
    player.now = 3400;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!strcmp(playback_frame(&player, BILINGUAL).lines[DISPATCH].zh, "第二句"));
    player.now = 5300;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(player.dispatch[0].sample.address == second.address && player.dispatch[0].sample.position == 134);
    assert(!strcmp(playback_frame(&player, BILINGUAL).lines[DISPATCH].zh, "空中支援"));
    assert(signals.estimates == 2 && signals.count == 1);
    signals_receive(&signals, &catalog, data, 5400, NULL);
    player.now = 5500;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(player.dispatch[0].sample.address == second.address && player.dispatch[0].sample.position == 334);
    second.stage = BOUND;
    signals_receive(&signals, &catalog, second, 5550, NULL);
    player.now = 5600;
    cursors[0] = 480;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(signals.count == 1 && player.dispatch[0].sample.position == 434);
    player.now = 5700;
    cursors[0] = 580;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(signals.count == 1 && player.dispatch[0].sample.position == 460 && signals.estimates == 2);
    player.now = 5800;
    cursors[0] = UINT32_MAX;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    player.delay = 0;
    player.enabled &= ~(1u << CENTRAL);
    signals_receive(&signals, &catalog, first, 6000, NULL);
    signals_receive(&signals, &catalog, first, 6030, NULL);
    signals_receive(&signals, &catalog, data, 6040, NULL);
    player.now = 6200;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    player.enabled = UINT32_MAX;
    cursors[0] = 0;
    first.stage = LOOKUP;
    signals_receive(&signals, &catalog, first, 7000, NULL);
    signals_receive(&signals, &catalog, first, 7020, NULL);
    signals_receive(&signals, &catalog, data, 7040, NULL);
    player.now = 7200;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(player.dispatch[0].sample.address == first.address);
    signals_receive(&signals, &catalog, second, 7300, NULL);
    player.now = 7400;
    cursors[0] = 100;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(player.dispatch[0].sample.address == first.address);
    player.now = 7500;
    cursors[0] = 200;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(player.dispatch[0].sample.address == second.address);
    player.now = 7600;
    cursors[0] = UINT32_MAX;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    cursors[0] = 0;
}

static void playback_test(void)
{
    assert(!catalog_open(&catalog, L"build\\invalid.vsc"));
    assert(catalog_open(&catalog, L"build\\plugins\\ViceSubNative\\catalog.vsc"));
    assert(!catalog_read(&catalog, UINT32_MAX, &recording));
    player.enabled = UINT32_MAX;
    player.dual = true;
    dispatch_test();
    incident_timing_test();
    incident_end_test();
    output_gate_test();
    dispatch_history_test();
    binding_recovery_test();
    officer_channel_test();
    field_identity_test();
    officer_context_test();
    officer_radio_test();
    fallback_test();
    uint32_t song = catalog_track(&catalog, 123);
    Signals signals = {0};
    Request first = {.address = catalog.slots[0].address}, second = {.address = catalog.slots[1].address};
    signals_receive(&signals, &catalog, first, 0, NULL);
    signals_receive(&signals, &catalog, second, 0, NULL);
    signals_receive(&signals, &catalog, second, 30, NULL);
    signals_receive(&signals, &catalog, first, 30, NULL);
    first.stage = second.stage = DATA;
    signals_receive(&signals, &catalog, second, 46, NULL);
    signals_receive(&signals, &catalog, first, 46, NULL);
    signals_receive(&signals, &catalog, first, 46, NULL);
    player.now = 110;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(signals.count == 2 && !dispatch_count());
    first.stage = second.stage = BOUND;
    second.channel = 1;
    signals_receive(&signals, &catalog, second, 130, NULL);
    signals_receive(&signals, &catalog, first, 130, NULL);
    player.now = 240;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(signals.count == 2 && !dispatch_count());
    player.now = 400;
    cursors[0] = 38;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count());
    assert(catalog_speech(&catalog, 0x9a7458e0, 0x0a8ac5ee) == catalog.slots + 2);
    assert(!catalog_speech(&catalog, 0x9a7458e1, 0x0a8ac5ee));
    assert(!playback_voice(&player, &catalog, PRIMARY, first.address, 0, NPC));
    assert(playback_voice(&player, &catalog, PRIMARY, catalog.slots[2].address, 0, NPC));
    assert(playback_voice(&player, &catalog, SECONDARY, catalog.slots[2].address, 0, NPC));
    player.voices[PRIMARY].speaker = 'B';
    player.voices[SECONDARY].speaker = 'A';
    Frame merged = playback_frame(&player, BILINGUAL);
    assert(merged.lines[PRIMARY].speaker == 'A' && merged.lines[PRIMARY].partner == 'B');
    assert(merged.lines[PRIMARY].alpha && !merged.lines[SECONDARY].alpha);
    player.voices[PRIMARY].speaker = 0;
    assert(playback_voice(&player, &catalog, SECONDARY, catalog.slots[3].address, 0, OFFICER));
    playback_track(&player, &catalog, song, 3500);
    player.now = 500;
    cursors[0] = 138;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(player.dispatch[0].sample.address == first.address && player.dispatch[0].sample.position == 138);
    Frame frame = playback_frame(&player, BILINGUAL);
    assert(!strcmp(frame.lines[DISPATCH].zh, "第一句"));
    assert(frame.lines[PRIMARY].kind == NPC && frame.lines[PRIMARY].alpha == 1);
    assert(frame.lines[SECONDARY].kind == OFFICER && frame.lines[SECONDARY].alpha == 1);
    assert(!strcmp(frame.lines[ACTIVE].zh, "音乐") && !strcmp(frame.lines[PREVIOUS].zh, "前一句"));
    assert(!strcmp(frame.lines[UPCOMING].zh, "后一句"));
    player.now = 700;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count());
    player.now = 2500;
    cursors[0] = 1000;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!strcmp(playback_frame(&player, BILINGUAL).lines[DISPATCH].zh, "第一句"));
    player.now = 3700;
    cursors[0] = 2200;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    frame = playback_frame(&player, BILINGUAL);
    assert(!strcmp(frame.lines[DISPATCH].original, "Second line"));
    assert(!frame.lines[PRIMARY].alpha && !frame.lines[SECONDARY].alpha && frame.lines[ACTIVE].kind == MUSIC);
    player.now = 4200;
    cursors[0] = UINT32_MAX;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(signals.count == 1 && !dispatch_count());
    player.now = 5200;
    cursors[1] = 50;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!dispatch_count());
    player.now = 5300;
    cursors[1] = 150;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(playback_frame(&player, BILINGUAL).lines[DISPATCH].kind == HELI);
    player.now = 5400;
    cursors[1] = 10;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    player.now = 6000;
    assert(playback_frame(&player, BILINGUAL).lines[ACTIVE].kind == MUSIC);
    playback_track(&player, &catalog, song, 2500);
    frame = playback_frame(&player, BILINGUAL);
    assert(!strcmp(frame.lines[ACTIVE].original, "Before") && frame.lines[ACTIVE].alpha < 1);
    playback_track(&player, &catalog, song, 3190);
    frame = playback_frame(&player, BILINGUAL);
    assert(frame.shift > 0.49f && frame.shift < 0.51f);
    playback_track(&player, &catalog, UINT32_MAX, 0);
    assert(playback_frame(&player, BILINGUAL).lines[ACTIVE].alpha == 0);
    assert(!catalog_program(&catalog, 0, 350203, UINT32_MAX));
    assert(!catalog_program(&catalog, 778, 350203, UINT32_MAX));
    assert(!catalog_program(&catalog, 777, 26000, UINT32_MAX));
    assert(!catalog_program(&catalog, 777, 350200, UINT32_MAX));
    const Program *talk = catalog_program(&catalog, 777, 350202, UINT32_MAX);
    assert(talk && talk->stream == 15);
    const Program *shared = catalog_program(&catalog, 779, 350203, UINT32_MAX);
    assert(shared && shared->station == 779 && shared->address == talk->address);
    uint32_t stem[] = {0x54414441, 0xff250001, 2, 64, 0, 0, 0, 0, 0, 15, 0, 0x48000000, 0, 0x55000000};
    assert(catalog_stem(&catalog, stem) == talk->address);
    Program conflicting[] = {*talk, *shared};
    conflicting[1].address = talk->address + 1;
    Catalog ambiguous = {.programs = conflicting, .program_count = 2};
    assert(catalog_stem(&ambiguous, stem) == UINT32_MAX);
    assert(catalog_program(&catalog, 777, 26000, talk->address)->stream == 17);
    signals_receive(&signals, &catalog, (Request){.address = talk->address, .stage = PROGRAM_DATA}, 6000, NULL);
    assert(signals.radio_source == talk->address && !playback_frame(&player, BILINGUAL).lines[PROGRAM].alpha);
    playback_track(&player, &catalog, talk->address, 345670);
    assert(!strcmp(playback_frame(&player, BILINGUAL).lines[PROGRAM].zh, "后半段"));
    playback_track(&player, &catalog, talk->address, 30000);
    assert(!playback_frame(&player, BILINGUAL).lines[PROGRAM].alpha);
    const Program *podcast = catalog_program(&catalog, 200, 612349, UINT32_MAX);
    assert(podcast && podcast->mode == PODCAST);
    assert(!catalog_program(&catalog, 777, 612349, UINT32_MAX));
    assert(catalog_program(&catalog, 777, 612349, podcast->address) == podcast);
    playback_track(&player, &catalog, podcast->address, 32000);
    assert(!strcmp(playback_frame(&player, BILINGUAL).lines[PROGRAM].zh, "播客"));
    playback_track(&player, &catalog, song, 3500);
    assert(!playback_frame(&player, BILINGUAL).lines[PROGRAM].alpha);
    signals_receive(&signals, &catalog, first, 6000, NULL);
    player.now = 6100;
    cursors[0] = 100;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    player.now = 6200;
    cursors[0] = 200;
    signals_dispatch(&signals, &player, &catalog, false, read_cursor, NULL);
    assert(!signals.count && !dispatch_count());
    signals_receive(&signals, &catalog, second, 6200, NULL);
    player.now = 22000;
    cursors[1] = 0;
    signals_dispatch(&signals, &player, &catalog, true, read_cursor, NULL);
    assert(!signals.count);
    assert(!playback_frame(&player, BILINGUAL).lines[DISPATCH].alpha);
    catalog_close(&catalog);
}

static void check_label(enum Category kind, char speaker, char partner, unsigned language, const char *expected)
{
    static uint8_t alpha[CANVAS_WIDTH * CANVAS_HEIGHT];
    Caption caption = {.kind = kind, .speaker = speaker, .partner = partner, .language = language,
                       .zh = "收到", .original = "Copy"};
    const uint8_t *pixels = hud_rasterize(&caption, true);
    assert(pixels);
    for (unsigned pos = 0; pos < sizeof alpha; ++pos)
        alpha[pos] = pixels[pos * 4 + 3];
    if (language == ORIGINAL)
        snprintf(caption.original, sizeof caption.original, "%sCopy", expected);
    else
        snprintf(caption.zh, sizeof caption.zh, "%s收到", expected);
    pixels = hud_rasterize(&caption, false);
    assert(pixels);
    for (unsigned pos = 0; pos < sizeof alpha; ++pos)
        assert(alpha[pos] == pixels[pos * 4 + 3]);
}

static void render_test(void)
{
    check_label(NPC, 'A', 0, CHINESE, "路人A：");
    check_label(OFFICER, 'A', 0, CHINESE, "警员A：");
    check_label(OFFICER, 'A', 'B', BILINGUAL, "警员A/B：");
    check_label(OFFICER_RADIO, 'A', 0, BILINGUAL, "警员A：");
    check_label(OFFICER_RADIO, 0, 0, CHINESE, "警员：");
    check_label(OFFICER_RADIO, 'B', 0, ORIGINAL, "OfficerB: ");
    Caption caption = {.kind = CENTRAL, .zh = "各单位注意，空中支援正在赶往现场。",
        .original = "All units, air support is on the way."};
    const uint8_t *pixels = hud_rasterize(&caption, true);
    assert(pixels);
    FILE *file = fopen("build/render.bmp", "wb");
    assert(file);
    BITMAPFILEHEADER header = {.bfType = 0x4d42, .bfOffBits = 54, .bfSize = 54 + 1024 * 256 * 4};
    BITMAPINFOHEADER bitmap = {.biSize = 40, .biWidth = 1024, .biHeight = -256,
        .biPlanes = 1, .biBitCount = 32, .biCompression = BI_RGB};
    fwrite(&header, sizeof header, 1, file);
    fwrite(&bitmap, sizeof bitmap, 1, file);
    unsigned area = 0;
    for (unsigned pos = 0; pos < 1024 * 256; ++pos) {
        const uint8_t *pixel = pixels + pos * 4;
        unsigned alpha = pixel[3];
        area += alpha > 0;
        for (int channel = 2; channel >= 0; --channel)
            fputc((pixel[channel] * alpha + (50 + 13 * channel) * (255 - alpha)) / 255, file);
        fputc(255, file);
    }
    assert(area > 4000);
    fclose(file);
    caption.zh[0] = 0;
    caption.original[0] = 0;
    for (unsigned repeat = 0; repeat < 8; ++repeat) {
        strcat(caption.zh, "沿着海岸公路继续前进，直到看见灯塔。");
        strcat(caption.original, "Stay on the coast road until the lighthouse comes into view. ");
    }
    pixels = hud_rasterize(&caption, true);
    unsigned bright = 0;
    for (unsigned pos = 0; pos < 1024 * 128; ++pos)
        bright += pixels[pos * 4] > 235;
    assert(bright > 1000);
    hud_close();
}

static void report(const char *format, ...)
{
    va_list args;
    va_start(args, format);
    vprintf(format, args);
    va_end(args);
    puts("");
}

static void replay_until(Signals *replay, uint64_t until, bool incident)
{
    while (replay->count && player.now < until) {
        player.now += until - player.now > 20 ? 20 : until - player.now;
        signals_dispatch(replay, &player, &catalog, incident, read_cursor, report);
        assert(incident || !dispatch_count());
    }
    player.now = until;
}

static void simulate_dispatch(Request request)
{
    static Playback simulated;
    simulated.enabled = UINT32_MAX;
    Signals signals = {0};
    request.stage = LOOKUP;
    signals_receive(&signals, &catalog, request, 0, NULL);
    signals_receive(&signals, &catalog, request, 30, NULL);
    request.stage = DATA;
    signals_receive(&signals, &catalog, request, 45, NULL);
    request.stage = LOOKUP;
    signals_receive(&signals, &catalog, request, 60, NULL);
    const Cue *cue = recording.cues;
    uint32_t midpoint = cue->start + (cue->end - cue->start) / 2;
    simulated.now = 45 + (midpoint < 70 ? 70 : midpoint);
    signals_dispatch(&signals, &simulated, &catalog, true, read_cursor, NULL);
    assert(signals.estimates == 1 && simulated.dispatch[0].sample.address == request.address);
    Frame frame = playback_frame(&simulated, BILINGUAL);
    assert(frame.lines[DISPATCH].alpha && frame.lines[DISPATCH].kind == recording.kind);
    assert(!memcmp(frame.lines[DISPATCH].zh, cue->zh, cue->zh_size));
    assert(!memcmp(frame.lines[DISPATCH].original, cue->original, cue->original_size));
}

static Request linked;

static bool find_logged(Request **requests, unsigned count)
{
    for (unsigned index = 0; index < count; ++index) {
        Request *request = requests[index];
        if (linked.stage == BOUND && request->offset == linked.offset && request->stream == linked.stream) {
            request->stage = BOUND;
            request->channel = linked.channel;
            request->bank = linked.bank;
            linked.stage = DATA;
        }
    }
    return true;
}

static void replay_event(Signals *replay, const char *line, uint64_t time_ms)
{
    uint64_t offset;
    unsigned stream;
    assert(sscanf(strstr(line, "asset=audio_"), "asset=audio_%llx_%x", &offset, &stream) == 2);
    player.now = time_ms;
    unsigned previous = replay->plays;
    unsigned position = 0;
    uint32_t address = UINT32_MAX;
    bool playing = strstr(line, "result=playing") != NULL;
    bool finished = strstr(line, "result=finished") || strstr(line, "result=detached");
    bool filtered = strstr(line, "result=no-incident") != NULL;
    if (strstr(line, "result=linked")) {
        unsigned bank, channel;
        assert(sscanf(strstr(line, "bank="), "bank=%u channel=%u", &bank, &channel) == 2 && channel < 1280);
        linked = (Request){.stage = BOUND, .offset = offset, .stream = stream, .channel = channel, .bank = bank};
        cursors[channel] = 1;
        replay->next_search = 0;
    } else if (playing || finished || (filtered && strstr(line, "progressed=1"))) {
        assert(sscanf(strstr(line, "positionMs="), "positionMs=%u", &position) == 1);
        for (unsigned index = 0; index < replay->count; ++index) {
            Request request = replay->dispatch[index].request;
            if (request.offset == offset && request.stream == stream && request.stage == BOUND) {
                address = request.address;
                cursors[request.channel] = finished ? UINT32_MAX : position;
            }
        }
        assert(address != UINT32_MAX);
    }
    signals_dispatch(replay, &player, &catalog, playing, read_cursor, NULL);
    assert(linked.stage != BOUND && !replay->estimates && replay->plays == previous + playing);
    if (playing) {
        bool matched = false;
        for (unsigned slot = 0; slot < DISPATCH_ROWS; ++slot) {
            DispatchSample sample = player.dispatch[slot].sample;
            matched |= sample.id && sample.address == address && sample.position == position;
        }
        assert(matched);
    }
}

static bool replay_officer(const char *line)
{
    unsigned voice, stream;
    uint64_t now;
    if (sscanf(line, "speech t=%llu voice=%x context=%*x take=%*u stream=%x", &now, &voice, &stream) != 3)
        return false;
    const Entry *entry = catalog_speech(&catalog, voice, stream);
    if (!entry || entry->key >> 29 != OFFICER_RADIO)
        return false;
    assert(catalog_read(&catalog, entry->address, &recording) && recording.kind == OFFICER_RADIO);
    static Playback simulated;
    Signals signals = {0};
    simulated.enabled = UINT32_MAX;
    simulated.call_count = 1;
    simulated.calls[0] = (OfficerCall){.id = ++simulated.next_dispatch, .start = now,
                                      .address = entry->address, .speaker = 'A'};
    const Cue *cue = recording.cues;
    simulated.now = now + cue->start + (cue->end - cue->start) / 2;
    signals_dispatch(&signals, &simulated, &catalog, false, read_cursor, NULL);
    Frame frame = playback_frame(&simulated, BILINGUAL);
    Caption *line_out = frame.lines + DISPATCH;
    assert(line_out->kind == OFFICER_RADIO && line_out->alpha && line_out->speaker == 'A');
    assert(cue->zh_size && !memcmp(line_out->zh, cue->zh, cue->zh_size));
    assert(cue->original_size && !memcmp(line_out->original, cue->original, cue->original_size));
    printf("Officer radio replay t=%llu voice=%08x stream=%08x\n", now, voice, stream);
    return true;
}

static bool replay_unmapped_program(const char *line)
{
    unsigned station_id, length;
    assert(sscanf(strstr(line, "station="), "station=%x", &station_id) == 1);
    assert(sscanf(strstr(line, "durationMs="), "durationMs=%u", &length) == 1);
    const Program *program = catalog_program(&catalog, station_id, length, UINT32_MAX);
    if (!program)
        return false;
    static Playback simulated;
    simulated.enabled = UINT32_MAX;
    playback_track(&simulated, &catalog, program->address, 0);
    assert(simulated.track.count && simulated.track.kind == RADIO);
    for (unsigned index = 0; index < simulated.track.count; ++index) {
        const Cue *cue = simulated.track.cues + index;
        simulated.position = cue->start + (cue->end - cue->start) / 2;
        Frame frame = playback_frame(&simulated, BILINGUAL);
        assert(frame.lines[PROGRAM].alpha && frame.lines[PROGRAM].zh[0]);
    }
    printf("Recovered program station=%08x durationMs=%u stream=%08x cues=%u\n",
           station_id, length, program->stream, simulated.track.count);
    return true;
}

static void verify_game(const wchar_t *path, const wchar_t *log)
{
    assert(catalog_open(&catalog, L"dist\\ViceSubNative\\catalog.vsc"));
    FILE *audio = _wfopen(path, L"rb");
    assert(audio);
    uint32_t header[65542];
    unsigned samples = 0, matches = 0, calls = 0;
    bool visited[16384] = {0};
    for (unsigned pos = 0; pos < catalog.bank_count; ++pos) {
        const Bank *bank = catalog.banks + pos;
        size_t words = bank->key[0] + 6;
        assert(words <= 65542 && !_fseeki64(audio, bank->offset, SEEK_SET));
        assert(fread(header, 4, words, audio) == words);
        assert(catalog_bank(&catalog, header, header + 4) == bank);
        for (unsigned index = 0; index < bank->key[0]; ++index) {
            Entry entry = catalog.slots[bank->base + index];
            if (entry.address == UINT32_MAX)
                continue;
            assert((entry.key & STREAM_MASK) == (header[4 + index] & STREAM_MASK));
            ++matches;
            calls += entry.key >> 29 == OFFICER_RADIO;
            unsigned block = entry.address / BLOCK_BYTES;
            assert(block < catalog.block_count);
            if (!visited[block]) {
                assert(catalog_read(&catalog, entry.address, &recording));
                assert(recording.kind == entry.key >> 29);
                visited[block] = true;
            }
        }
    }
    for (unsigned pos = 0; pos < catalog.track_count; ++pos) {
        Entry item = catalog.tracks[pos];
        assert(catalog_track(&catalog, item.key) == item.address);
        assert(catalog_read(&catalog, item.address, &recording));
        assert(recording.kind == MUSIC);
        visited[item.address / BLOCK_BYTES] = true;
    }
    unsigned podcasts = 0;
    for (unsigned pos = 0; pos < catalog.program_count; ++pos) {
        const Program *program = catalog.programs + pos;
        assert(catalog_read(&catalog, program->address, &recording) && recording.kind == RADIO);
        visited[program->address / BLOCK_BYTES] = true;
        assert(catalog_program(&catalog, program->station ? program->station : 1, program->duration,
                               program->address) == program);
        if (program->mode == PODCAST) {
            assert(catalog_program(&catalog, 1, program->duration, UINT32_MAX) == program);
            ++podcasts;
        }
    }
    printf("Verified %u program entries including %u unique podcast durations, %u voices, %u officer radio slots\n",
           catalog.program_count, podcasts, catalog.voice_count, calls);
    for (unsigned pos = 0; pos < catalog.block_count; ++pos)
        assert(visited[pos]);
    if (log) {
        wchar_t runner[1024];
        assert(GetFullPathNameW(log, 1024, runner, NULL));
        wchar_t *separator = wcsrchr(runner, L'\\');
        assert(separator);
        *separator = 0;
        printf("Saved speaker preference: %d\n", profile_read(runner));
        FILE *input = _wfopen(log, L"rb");
        assert(input);
        Signals replay = {0};
        memset(&player, 0, sizeof player);
        player.enabled = UINT32_MAX;
        bool incident = false;
        unsigned queries = 0, summaries = 0, expected = 0, early = 0, suppressed = 0, speech_calls = 0;
        unsigned simulated[CATEGORY_COUNT] = {0}, unmapped = 0, recovered = 0, unconfirmed = 0;
        char line[2048];
        while (fgets(line, sizeof line, input)) {
            if (strstr(line, "media t=") && strstr(line, "result=unmapped")) {
                ++unmapped;
                recovered += replay_unmapped_program(line);
                continue;
            }
            const char *speech = strstr(line, "speech t=");
            if (speech) {
                speech_calls += replay_officer(speech);
                continue;
            }
            char *law = strstr(line, "law t=");
            if (law) {
                unsigned level;
                assert(sscanf(law, "law t=%*f wanted=%u", &level) == 1);
                incident = level > 0 || strstr(law, "dispatch=true");
                continue;
            }
            char *asset = strstr(line, "asset=audio_");
            char *scanner = strstr(line, "scanner t=");
            char *dispatch = strstr(line, "dispatch t=");
            if (!asset || (!scanner && !dispatch))
                continue;
            uint64_t time_ms;
            if (scanner) {
                double time;
                assert(sscanf(scanner, "scanner t=%lf", &time) == 1);
                time_ms = (uint64_t)(time * 1000 + 0.5);
            } else {
                assert(sscanf(dispatch, "dispatch t=%llu", &time_ms) == 1);
                if (strstr(dispatch, "result=loaded") && strstr(dispatch, "lookups="))
                    replay.find_channels = find_logged;
                if (!strstr(dispatch, "index=")) {
                    if (replay.find_channels) {
                        replay_event(&replay, dispatch, time_ms);
                        early += strstr(dispatch, "result=estimated") != NULL;
                        expected += strstr(dispatch, "result=playing") != NULL;
                        suppressed += strstr(dispatch, "result=no-incident") != NULL;
                        unconfirmed += strstr(dispatch, "result=not-played") != NULL;
                    }
                    continue;
                }
            }
            if (replay.find_channels)
                player.now = time_ms;
            else
                replay_until(&replay, time_ms, incident);
            unsigned long long offset;
            unsigned stream, index;
            assert(sscanf(asset, "asset=audio_%llx_%x index=%u", &offset, &stream, &index) == 3);
            assert(!_fseeki64(audio, offset, SEEK_SET) && fread(header, 4, 4, audio) == 4);
            assert(header[2] < 65536 && index < header[2]);
            assert(fread(header + 4, 4, header[2] + 2, audio) == header[2] + 2);
            const Bank *bank = catalog_bank(&catalog, header, header + 4);
            assert(bank);
            Entry entry = catalog.slots[bank->base + index];
            assert((entry.key & STREAM_MASK) == stream && catalog_read(&catalog, entry.address, &recording));
            assert(recording.kind == entry.key >> 29);
            for (unsigned cue = 0; cue < recording.count; ++cue)
                assert(recording.cues[cue].zh_size && recording.cues[cue].original_size);
            enum Stage stage = !scanner || strstr(scanner, "stage=data") ? DATA : LOOKUP;
            Request request = {.offset = offset, .stream = stream, .index = index,
                               .address = entry.address, .stage = stage};
            if (dispatch && strstr(dispatch, "result=loaded") && !strstr(dispatch, "lookups=")) {
                simulate_dispatch(request);
                ++simulated[recording.kind];
            }
            if (dispatch && strstr(dispatch, "lookups=") && (replay.find_channels || strstr(dispatch, "start="))) {
                unsigned lookups;
                assert(sscanf(strstr(dispatch, "lookups="), "lookups=%u", &lookups) == 1 && lookups < 100);
                incident = strstr(dispatch, "result=scheduled") != NULL;
                expected += incident;
                ++summaries;
                Request lookup_event = request;
                lookup_event.stage = LOOKUP;
                for (unsigned repeat = 0; repeat < lookups; ++repeat)
                    signals_receive(&replay, &catalog, lookup_event, player.now, NULL);
            }
            signals_receive(&replay, &catalog, request, player.now, NULL);
            queries += stage == LOOKUP;
            samples += stage == DATA;
        }
        fclose(input);
        if (unmapped)
            printf("Program replay: prior-unmapped=%u recovered=%u\n", unmapped, recovered);
        assert(samples || speech_calls);
        replay_until(&replay, player.now + 60000, replay.find_channels || incident);
        assert(!replay.count && !dispatch_count());
        if (replay.find_channels) {
            assert(replay.plays == expected && !replay.estimates);
            printf("Cursor replay: loads=%u prior-no-incident=%u prior-not-played=%u prior-estimates=%u "
                   "confirmed=%u expired-in-replay=%u estimates=%u\n",
                   samples, suppressed, unconfirmed, early, replay.plays, replay.expired, replay.estimates);
        } else if (!queries) {
            assert(!replay.plays);
            assert(replay.estimates == expected);
        }
        printf("Replay data=%u recordedLookups=%u reconstructedSummaries=%u estimated=%u\n",
               samples, queries, summaries, replay.estimates);
        if (simulated[CENTRAL] || simulated[HELI] || simulated[AVIATION])
            printf("Simulated repeated lookups + incident, no binding: central=%u heli=%u aviation=%u\n",
                   simulated[CENTRAL], simulated[HELI], simulated[AVIATION]);
    }
    printf("Validated %u banks, %u slots with captions, %u blocks, %u track keys, %u recorded requests\n",
           catalog.bank_count, matches, catalog.block_count, catalog.track_count, samples);
    fclose(audio);
    catalog_close(&catalog);
}

int wmain(int argc, wchar_t **argv)
{
    assert(profile_read(L"build\\on") == 1);
    assert(profile_read(L"build\\on\\bin") == 1);
    assert(profile_read(L"build\\off") == 0);
    assert(profile_read(L"build\\invalid") == -1);
    assert(profile_read(L"build\\missing") == -1);
    plugin_test();
    mark_test();
    playback_test();
    render_test();
    if (argc > 1)
        verify_game(argv[1], argc > 2 ? argv[2] : NULL);
    puts("Native tests passed");
    return 0;
}
