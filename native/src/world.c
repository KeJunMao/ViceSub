#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <math.h>
#include <string.h>
#include "world.h"
#include "audio.h"

enum { NEARBY_LIMIT = 64, SPEAKER_LETTERS = 26, SPEAKER_IDLE_MS = 12000 };

typedef struct {
    uint64_t low, high;
} Ped;

typedef struct {
    float east, north, height;
} Point;

typedef struct {
    Ped ped;
    uint32_t voice, stream, address;
    uint64_t start, end, call_id;
    enum Category kind;
    int lane;
    float distance;
    bool talking, in_range, unresolved;
} Actor;

typedef struct {
    Ped ped;
    uint64_t until;
} Speaker;

static Actor actors[NEARBY_LIMIT];
static Speaker speakers[OFFICER + 1][SPEAKER_LETTERS];
static unsigned count;
static uint64_t refresh;

static bool same(Ped first, Ped second)
{
    return first.low == second.low && first.high == second.high;
}

static char remember_speaker(Ped ped, enum Category kind, uint64_t now)
{
    Speaker *group = speakers[kind];
    unsigned oldest = 0;
    for (unsigned index = 0; index < SPEAKER_LETTERS; ++index) {
        Speaker *item = group + index;
        if (item->until <= now)
            item->until = 0;
        if (item->until && same(item->ped, ped)) {
            item->until = now + SPEAKER_IDLE_MS;
            return (char)('A' + index);
        }
        if (item->until < group[oldest].until)
            oldest = index;
    }
    group[oldest] = (Speaker){.ped = ped, .until = now + SPEAKER_IDLE_MS};
    return (char)('A' + oldest);
}

static bool invoke(const vise_host_api_v1 *api, uint64_t hash, vise_native_ctx_v1 *call, unsigned returns)
{
    call->size = sizeof *call;
    return api->invoke_native && api->invoke_native(api->ctx, hash, call) == VISE_OK &&
           call->return_count >= returns;
}

static Ped player_ped(const vise_host_api_v1 *api)
{
    vise_native_ctx_v1 call = {0};
    if (!invoke(api, 0x6471f11ff69d8a77ULL, &call, 2))
        return (Ped){0};
    return (Ped){call.returns[0], call.returns[1]};
}

static uint32_t status(const vise_host_api_v1 *api, uint64_t hash, Ped ped)
{
    vise_native_ctx_v1 call = {.arg_count = 2, .args = {ped.low, ped.high}};
    return invoke(api, hash, &call, 1) ? (uint32_t)call.returns[0] : 0;
}

static bool exists(const vise_host_api_v1 *api, Ped ped)
{
    return (ped.low || ped.high) && status(api, 0xd1f0e9882bd42914ULL, ped);
}

bool world_radio(const vise_host_api_v1 *api, VehicleRadio *radio)
{
    *radio = (VehicleRadio){0};
    Ped player = player_ped(api);
    vise_native_ctx_v1 vehicle = {.arg_count = 3, .args = {player.low, player.high, 0}};
    if (!exists(api, player) || !invoke(api, 0xe5d157829f6b52feULL, &vehicle, 2))
        return false;
    Ped entity = {vehicle.returns[0], vehicle.returns[1]};
    if (!exists(api, entity))
        return true;
    radio->low = entity.low;
    radio->high = entity.high;
    radio->station = status(api, 0x383462bd52ad0e50ULL, entity);
    vise_native_ctx_v1 power = {.arg_count = 3, .args = {entity.low, entity.high, 0}};
    radio->on = invoke(api, 0x2d6c7d8a73506b74ULL, &power, 1) && (uint32_t)power.returns[0] == 1;
    return true;
}

bool world_incident(const vise_host_api_v1 *api)
{
    Ped player = player_ped(api);
    if (!exists(api, player))
        return false;
    uint32_t wanted = status(api, 0xf6740262543acd06ULL, player);
    return (wanted && wanted <= 6) || status(api, 0x2c0da863d96cbf7cULL, player) == 1;
}

static bool coordinates(const vise_host_api_v1 *api, Ped ped, Point *point)
{
    vise_native_ctx_v1 call = {.arg_count = 3, .args = {ped.low, ped.high, 1}};
    if (!invoke(api, 0x6c660bb25792a0f9ULL, &call, 2))
        return false;
    memcpy(point, call.returns, sizeof *point);
    return isfinite(point->east) && isfinite(point->north) && isfinite(point->height);
}

static unsigned nearby(const vise_host_api_v1 *api, Ped player, Ped *peds)
{
    _Alignas(16) uint64_t output[8] = {0};
    vise_native_ctx_v1 call = {.arg_count = 4, .args = {player.low, player.high, (uintptr_t)output, UINT32_MAX}};
    if (!invoke(api, 0x8173b594dc070a03ULL, &call, 0) || output[0] < 65536 || output[0] >= (1ULL << 47))
        return 0;
    uint64_t length = 0;
    HANDLE process = GetCurrentProcess();
    if (!ReadProcessMemory(process, (const void *)(output[0] + 16), &length, sizeof length, NULL) ||
        !length || length > 512)
        return 0;
    if (length > NEARBY_LIMIT)
        length = NEARBY_LIMIT;
    return ReadProcessMemory(process, (const void *)(output[0] + 40), peds, length * sizeof *peds, NULL)
        ? (unsigned)length : 0;
}

static void scan(const vise_host_api_v1 *api, Ped player)
{
    Ped peds[NEARBY_LIMIT];
    unsigned length = nearby(api, player, peds), used = 0;
    Actor next[NEARBY_LIMIT];
    for (unsigned index = 0; index < length; ++index) {
        Ped ped = peds[index];
        if (same(ped, player) || !exists(api, ped) || !status(api, 0xd225b15a307e896eULL, ped))
            continue;
        unsigned prior = 0;
        while (prior < used && !same(next[prior].ped, ped))
            ++prior;
        if (prior < used)
            continue;
        prior = 0;
        while (prior < count && !same(actors[prior].ped, ped))
            ++prior;
        next[used++] = prior < count ? actors[prior] : (Actor){.ped = ped};
    }
    memcpy(actors, next, used * sizeof *actors);
    count = used;
}

static bool sample(const vise_host_api_v1 *api, Actor *actor, Point origin, Catalog *catalog,
                   unsigned radius, uint64_t now, Report report)
{
    Ped ped = actor->ped;
    Point point;
    if (!exists(api, ped) || !status(api, 0xa05c61368d6f8dcaULL, ped) || !coordinates(api, ped, &point)) {
        actor->talking = false;
        actor->unresolved = false;
        return false;
    }
    float east = point.east - origin.east, north = point.north - origin.north, height = point.height - origin.height;
    actor->distance = sqrtf(east * east + north * north + height * height);
    bool in_range = actor->distance <= radius;
    vise_native_ctx_v1 call = {.size = sizeof call, .arg_count = 2, .args = {ped.low, ped.high}};
    Speech speech;
    uint32_t context = audio_speech(api, &call, &speech);
    if (!context) {
        if (!actor->unresolved && report && in_range)
            report("[ViceSubNative] speech t=%llu meters=%.1f result=unresolved", now, actor->distance);
        actor->unresolved = true;
        actor->talking = false;
        return false;
    }
    actor->unresolved = false;
    uint32_t stream = audio_stream(&speech);
    bool changed = !actor->talking || actor->voice != speech.voice || actor->stream != stream;
    if (changed) {
        actor->start = now;
        actor->end = 0;
        actor->call_id = 0;
        actor->lane = -1;
        actor->voice = speech.voice;
        actor->stream = stream;
        const Entry *entry = catalog_speech(catalog, speech.voice, stream);
        actor->address = entry ? entry->address : UINT32_MAX;
        actor->kind = entry ? entry->key >> 29 : NPC;
        if (entry && actor->kind == NPC && status(api, 0xcc532654bf7ae433ULL, ped) == 1)
            actor->kind = OFFICER;
        actor->talking = true;
    }
    in_range |= actor->kind == OFFICER || actor->kind == OFFICER_RADIO;
    if (report && (changed || actor->in_range != in_range))
        report("[ViceSubNative] speech t=%llu voice=%08x context=%08x take=%u stream=%08x meters=%.1f result=%s",
               now, speech.voice, context, speech.take, stream, actor->distance,
               !in_range ? "distant" : actor->address == UINT32_MAX ? "no-caption" :
               actor->kind == OFFICER_RADIO ? "officer-radio" : "candidate");
    actor->in_range = in_range;
    return in_range && actor->address != UINT32_MAX && (!actor->end || now < actor->end);
}

static void fill_lane(Playback *player, Catalog *catalog, Actor **waiting, unsigned length,
                      Actor **selected, int lane)
{
    Voice *voice = player->voices + lane;
    voice->end = 0;
    for (;;) {
        Actor *nearest = NULL;
        for (unsigned index = 0; index < length; ++index) {
            Actor *actor = waiting[index];
            if (actor->lane >= 0 || actor->address == UINT32_MAX || (actor->end && actor->end <= player->now))
                continue;
            if (!nearest || (actor->kind == OFFICER && nearest->kind != OFFICER) ||
                (actor->kind == nearest->kind && actor->distance < nearest->distance))
                nearest = actor;
        }
        if (!nearest)
            return;
        uint64_t start = nearest->start + player->delay;
        if (!playback_voice(player, catalog, lane, nearest->address, start, nearest->kind)) {
            nearest->address = UINT32_MAX;
            continue;
        }
        nearest->end = voice->end;
        if (player->now >= nearest->end) {
            voice->end = 0;
            continue;
        }
        nearest->lane = lane;
        selected[lane] = nearest;
        return;
    }
}

static void officer_call(Playback *player, Actor *actor, Report report)
{
    char speaker = remember_speaker(actor->ped, OFFICER, player->now);
    if (!actor->call_id) {
        for (unsigned slot = 0; slot < DISPATCH_ROWS; ++slot) {
            DispatchSample sample = player->dispatch[slot].sample;
            if (sample.id && sample.address == actor->address)
                actor->call_id = sample.id;
        }
        if (!actor->call_id)
            actor->call_id = ++player->next_dispatch;
        if (report)
            report("[ViceSubNative] officer-radio t=%llu voice=%08x stream=%08x address=%08x meters=%.1f tag=%c source=speech",
                   player->now, actor->voice, actor->stream, actor->address, actor->distance, speaker);
    }
    unsigned index = 0;
    while (index < player->call_count && player->calls[index].id > actor->call_id)
        ++index;
    if (index == DISPATCH_ROWS)
        return;
    if (player->call_count < DISPATCH_ROWS)
        ++player->call_count;
    for (unsigned slot = player->call_count - 1; slot > index; --slot)
        player->calls[slot] = player->calls[slot - 1];
    player->calls[index] = (OfficerCall){.id = actor->call_id, .start = actor->start,
                                        .address = actor->address, .speaker = speaker};
}

void world_sample(const vise_host_api_v1 *api, Playback *player, Catalog *catalog, unsigned radius, Report report)
{
    uint64_t tracked[DISPATCH_ROWS];
    unsigned tracked_count = 0;
    for (unsigned slot = 0; slot < player->call_count; ++slot)
        if (player->calls[slot].tracked)
            tracked[tracked_count++] = player->calls[slot].id;
    player->call_count = 0;
    Ped subject = player_ped(api);
    Point origin;
    if (!exists(api, subject) || !coordinates(api, subject, &origin)) {
        count = 0;
        refresh = 0;
        memset(speakers, 0, sizeof speakers);
    } else if (player->now >= refresh) {
        scan(api, subject);
        refresh = player->now + 350;
    }
    Actor *selected[2] = {0}, *waiting[NEARBY_LIMIT];
    unsigned length = 0, officers = 0;
    int lanes = player->dual ? 2 : 1;
    for (unsigned index = 0; index < count; ++index) {
        Actor *actor = actors + index;
        if (!sample(api, actor, origin, catalog, radius, player->now, report) ||
            !(player->enabled & (1u << actor->kind))) {
            actor->lane = -1;
            continue;
        }
        if (actor->kind == OFFICER_RADIO) {
            officer_call(player, actor, report);
            continue;
        }
        if (actor->kind != NPC && actor->kind != OFFICER)
            continue;
        officers += actor->kind == OFFICER;
        if (actor->lane >= 0 && actor->lane < lanes) {
            selected[actor->lane] = actor;
        } else {
            actor->lane = -1;
            waiting[length++] = actor;
        }
    }
    for (unsigned slot = 0; slot < player->call_count; ++slot)
        for (unsigned index = 0; index < tracked_count; ++index)
            if (player->calls[slot].id == tracked[index])
                player->calls[slot].tracked = true;
    unsigned civilians = 0;
    for (int lane = PRIMARY; lane < lanes; ++lane) {
        Actor *actor = selected[lane];
        if (!actor || actor->kind != NPC)
            continue;
        if (officers + civilians < (unsigned)lanes) {
            ++civilians;
        } else {
            actor->lane = -1;
            selected[lane] = NULL;
            waiting[length++] = actor;
        }
    }
    for (int lane = PRIMARY; lane < lanes; ++lane) {
        bool changed = !selected[lane];
        if (changed)
            fill_lane(player, catalog, waiting, length, selected, lane);
        const Actor *actor = selected[lane];
        if (!actor)
            continue;
        Voice *voice = player->voices + lane;
        voice->speaker = remember_speaker(actor->ped, actor->kind, player->now);
        if (changed && report)
            report("[ViceSubNative] dialogue t=%llu stream=%08x meters=%.1f lane=%d start=%llu end=%llu role=%s tag=%c",
                   player->now, actor->stream, actor->distance, lane, voice->start, actor->end,
                   actor->kind == NPC ? "npc" : "officer", voice->speaker);
    }
    if (!player->dual)
        player->voices[SECONDARY].end = 0;
}

void world_reset(void)
{
    memset(actors, 0, sizeof actors);
    memset(speakers, 0, sizeof speakers);
    count = 0;
    refresh = 0;
}
