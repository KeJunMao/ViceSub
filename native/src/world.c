#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <math.h>
#include <string.h>
#include "world.h"

enum { SPEAKER_LETTERS = 26, SPEAKER_IDLE_MS = 12000, ROSTER_MS = 350 };

typedef struct {
    uint64_t low, high;
} Ped;

typedef struct {
    float east, north, height;
} Point;

typedef struct {
    Ped ped;
    uint32_t voice, stream, address;
    SpeechDetails details;
    uint64_t start, end, call_id;
    enum Category kind;
    enum OfficerRoute route;
    int lane;
    float distance;
    bool talking, in_range, unresolved, extended, channel_only;
} Actor;

typedef struct {
    Ped ped;
    uint64_t until;
} Speaker;

static Actor actors[ACTOR_LIMIT];
static Speaker speakers[OFFICER + 1][SPEAKER_LETTERS];
static unsigned count;
static uint64_t last_scan;
static bool extended_scan;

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

static bool radio_on(const vise_host_api_v1 *api, Ped entity)
{
    vise_native_ctx_v1 power = {.arg_count = 3, .args = {entity.low, entity.high, 0}};
    return invoke(api, 0x2d6c7d8a73506b74ULL, &power, 1) && (uint32_t)power.returns[0] == 1;
}

bool world_radio(const vise_host_api_v1 *api, VehicleRadio *radio)
{
    *radio = (VehicleRadio){.equipped = -1};
    Ped player = player_ped(api);
    vise_native_ctx_v1 vehicle = {.arg_count = 3, .args = {player.low, player.high, 0}};
    if (!exists(api, player) || !invoke(api, 0xe5d157829f6b52feULL, &vehicle, 2))
        return false;
    Ped entity = {vehicle.returns[0], vehicle.returns[1]};
    if (!exists(api, entity))
        return true;
    radio->low = entity.low;
    radio->high = entity.high;
    vise_native_ctx_v1 equipment = {0};
    if (invoke(api, 0x0045375eef69681dULL, &equipment, 1) && equipment.returns[0] <= 1)
        radio->equipped = (int)equipment.returns[0];
    radio->law = status(api, 0x1a222320871fded3ULL, entity) == 1;
    radio->station = status(api, 0x383462bd52ad0e50ULL, entity);
    radio->on = radio_on(api, entity);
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

static float distance_between(Point origin, Point point)
{
    float east = point.east - origin.east, north = point.north - origin.north, height = point.height - origin.height;
    return sqrtf(east * east + north * north + height * height);
}

enum { OBJECT_LIMIT = 256, RADIO_RESCAN_MS = 400 };

typedef struct {
    Ped items[OBJECT_LIMIT];
    unsigned count, scanned;
    uint64_t refresh;
    bool enumerated;
} RadioObjects;

static void consider_object(const vise_host_api_v1 *api, RadioObjects *objects, Ped entity, bool known_model)
{
    if (!exists(api, entity) || !status(api, 0x5c8a0210f5d85ab9ULL, entity))
        return;
    ++objects->scanned;
    if (!known_model && !radio_on(api, entity))
        return;
    for (unsigned index = 0; index < objects->count; ++index)
        if (same(entity, objects->items[index]))
            return;
    if (objects->count < OBJECT_LIMIT)
        objects->items[objects->count++] = entity;
}

static uint32_t create_set(const vise_host_api_v1 *api)
{
    vise_native_ctx_v1 thread = {0}, create = {.arg_count = 1};
    if (!invoke(api, 0x9410969faaada3cbULL, &thread, 1) || !(uint32_t)thread.returns[0] ||
        !invoke(api, 0xccdff9a55e50e9f7ULL, &create, 1))
        return 0;
    uint32_t set = (uint32_t)create.returns[0];
    return set != UINT32_MAX ? set : 0;
}

static void destroy_set(const vise_host_api_v1 *api, uint32_t set)
{
    vise_native_ctx_v1 destroy = {.arg_count = 1, .args = {set}};
    invoke(api, 0xefab646d8ed43960ULL, &destroy, 0);
}

static Ped indexed_entity(const vise_host_api_v1 *api, uint32_t set, unsigned index, uint64_t convert)
{
    vise_native_ctx_v1 item = {.arg_count = 2, .args = {index, set}};
    if (!invoke(api, 0xf05489edd8a5d1d3ULL, &item, 1) || !(uint32_t)item.returns[0])
        return (Ped){0};
    vise_native_ctx_v1 entity = {.arg_count = 1, .args = {item.returns[0]}};
    if (!invoke(api, convert, &entity, 2))
        return (Ped){0};
    return (Ped){entity.returns[0], entity.returns[1]};
}

static void scan_objects(const vise_host_api_v1 *api, Point origin, float range, RadioObjects *objects)
{
    uint32_t set = create_set(api);
    if (!set)
        return;
    vise_native_ctx_v1 query = {.arg_count = 5, .args = {0, 0, 0, set, 3}};
    memcpy(query.args, &origin, sizeof origin);
    memcpy(query.args + 2, &range, sizeof range);
    if (invoke(api, 0xf9ace1e1a64a83b4ULL, &query, 1) && query.returns[0] <= OBJECT_LIMIT) {
        objects->enumerated = true;
        for (unsigned index = 0; index < query.returns[0]; ++index)
            consider_object(api, objects, indexed_entity(api, set, index, 0xafe31a23e7fecc6dULL), false);
    }
    destroy_set(api, set);
}

static void scan_radio_models(const vise_host_api_v1 *api, Point origin, float range, RadioObjects *objects)
{
    static const uint64_t models[] = {
        0xcfb4ad68c80e22a4ULL, 0xfa161dcb900a9258ULL, 0xd6e689d51ef2aa32ULL, 0x60ee0ff67cf9dd75ULL,
        0x36f08028cfc3ce3dULL, 0x0bc2d03b8f26694cULL, 0x4f0fc6dfc279b037ULL, 0xff912a346f0a3213ULL,
        0x876e8ac60686c9bcULL, 0x86e910adb8fec0f3ULL, 0x3496397400f0a2ecULL, 0xc6bd7f71eabb3f0aULL,
        0x539ec21fe051a59eULL, 0xddaf178a733b16b6ULL
    };
    for (unsigned index = 0; index < sizeof models / sizeof *models; ++index) {
        vise_native_ctx_v1 query = {.arg_count = 6, .args = {0, 0, 0, models[index], 0, 0}};
        memcpy(query.args, &origin, sizeof origin);
        memcpy(query.args + 2, &range, sizeof range);
        if (!invoke(api, 0xb6c9bc961ebc05ddULL, &query, 2))
            continue;
        Ped entity = {query.returns[0], query.returns[1]};
        vise_native_ctx_v1 model = {.arg_count = 2, .args = {entity.low, entity.high}};
        if (exists(api, entity) && invoke(api, 0x6def2c9a2589560cULL, &model, 1) && model.returns[0] == models[index])
            consider_object(api, objects, entity, true);
    }
}

static RadioObjects objects;

NearbyRadio world_nearby_radio(const vise_host_api_v1 *api, uint64_t now, unsigned radius, Report report)
{
    NearbyRadio result = {0};
    if (!radius) {
        objects.refresh = 0;
        objects.count = 0;
        return result;
    }
    Ped player = player_ped(api);
    Point origin;
    if (!exists(api, player) || !coordinates(api, player, &origin)) {
        objects.refresh = 0;
        return result;
    }
    bool rescan = now >= objects.refresh;
    if (rescan) {
        objects = (RadioObjects){.refresh = now + RADIO_RESCAN_MS};
        scan_objects(api, origin, radius + 3.0f, &objects);
        if (!objects.count)
            scan_radio_models(api, origin, radius + 3.0f, &objects);
    }
    result.scanned = objects.scanned;
    result.enumerated = objects.enumerated;
    for (unsigned index = 0; index < objects.count; ++index) {
        Ped entity = objects.items[index];
        Point point;
        if (!exists(api, entity) || !coordinates(api, entity, &point))
            continue;
        float distance = distance_between(origin, point);
        bool on = radio_on(api, entity);
        uint32_t station = status(api, 0x383462bd52ad0e50ULL, entity);
        uint32_t tuned = !station || report ? status(api, 0x54a9d57abe784094ULL, entity) : 0;
        uint64_t hash = 0;
        float loudness = 0;
        if (report) {
            vise_native_ctx_v1 model = {.arg_count = 2, .args = {entity.low, entity.high}};
            if (invoke(api, 0x6def2c9a2589560cULL, &model, 1))
                hash = model.returns[0];
            uint32_t bits = status(api, 0x93d7d93c96518e53ULL, entity);
            memcpy(&loudness, &bits, sizeof loudness);
            if (rescan)
                report("receiver t=%llu model=%016llx meters=%.2f power=%u station=%08x tuned=%08x volume=%.3f",
                       now, hash, distance, (unsigned)on, station, tuned, loudness);
        }
        if (!on || !isfinite(distance))
            continue;
        ++result.powered;
        uint32_t current = station ? station : tuned;
        bool usable = distance <= radius && current && current != 0x077e9145 && current != UINT32_MAX;
        if (result.selected && !usable)
            continue;
        if (usable == result.selected && (result.low || result.high) && distance >= result.distance)
            continue;
        result.low = entity.low;
        result.high = entity.high;
        result.distance = distance;
        result.model = hash;
        result.tuned = tuned;
        result.station = current;
        result.loudness = loudness;
        result.selected = usable;
    }
    return result;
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

static void add_actor(const vise_host_api_v1 *api, Actor *next, unsigned *used, Ped player, Ped ped, bool extended)
{
    if (*used == ACTOR_LIMIT || same(ped, player) || !(ped.low || ped.high))
        return;
    for (unsigned index = 0; index < *used; ++index)
        if (same(next[index].ped, ped))
            return;
    if (!exists(api, ped) || !status(api, 0xd225b15a307e896eULL, ped) ||
        (extended && status(api, 0xcc532654bf7ae433ULL, ped) != 1))
        return;
    unsigned prior = 0;
    while (prior < count && !same(actors[prior].ped, ped))
        ++prior;
    next[*used] = prior < count ? actors[prior] : (Actor){.ped = ped};
    next[*used].extended = extended;
    ++*used;
}

static void scan(const vise_host_api_v1 *api, Ped player, bool extended, uint64_t now, Report diagnostic)
{
    Ped peds[NEARBY_LIMIT];
    unsigned length = nearby(api, player, peds), used = 0;
    Actor next[ACTOR_LIMIT];
    for (unsigned index = 0; index < length; ++index)
        add_actor(api, next, &used, player, peds[index], false);
    unsigned local = used;
    uint32_t set = extended ? create_set(api) : 0;
    if (set) {
        vise_native_ctx_v1 query = {.arg_count = 3, .args = {player.low, player.high, set}};
        vise_native_ctx_v1 size = {.arg_count = 1, .args = {set}};
        bool valid = invoke(api, 0x81699b9b6375d40cULL, &query, 0) &&
                     invoke(api, 0x539fe756aa0d1c8aULL, &size, 1) && size.returns[0] <= OBJECT_LIMIT;
        if (valid) {
            for (unsigned index = 0; index < size.returns[0] && used < ACTOR_LIMIT; ++index)
                add_actor(api, next, &used, player, indexed_entity(api, set, index, 0xbf98232bc004eaacULL), true);
        }
        destroy_set(api, set);
        if (diagnostic)
            diagnostic("officers t=%llu nearby=%u dispatched=%u extra=%u result=%s", now, local,
                       (unsigned)size.returns[0], used - local, valid ? "ok" : "invalid");
    } else if (extended && diagnostic) {
        diagnostic("officers t=%llu nearby=%u result=unavailable", now, local);
    }
    memcpy(actors, next, used * sizeof *actors);
    count = used;
    last_scan = now;
    extended_scan = extended;
}

static const Transmission *bound_speech(const Signals *signals, const Speech *speech, uint32_t address)
{
    const Transmission *match = NULL;
    for (unsigned index = 0; index < signals->count; ++index) {
        const Transmission *item = signals->dispatch + index;
        const Request *request = &item->request;
        if ((item->kind != OFFICER && item->kind != OFFICER_RADIO) || request->stage != BOUND)
            continue;
        if (request->voice && speech->query_hash) {
            if (request->query_hash != speech->query_hash || request->voice != speech->voice)
                continue;
        } else if (!playback_same_speech(request->address, request->voice, address, speech->voice)) {
            continue;
        }
        if (match)
            return NULL;
        match = item;
    }
    return match;
}

static bool sample(const vise_host_api_v1 *api, Actor *actor, Point origin, Catalog *catalog,
                   unsigned radius, uint64_t now, const Signals *signals, Report report, Report diagnostic)
{
    Ped ped = actor->ped;
    Point point;
    if (!exists(api, ped) || !status(api, 0xa05c61368d6f8dcaULL, ped) || !coordinates(api, ped, &point)) {
        actor->talking = false;
        actor->unresolved = false;
        return false;
    }
    actor->distance = distance_between(origin, point);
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
    uint32_t stream = speech.query_hash ? speech.query_hash & STREAM_MASK : audio_candidate(speech.partial, speech.take);
    bool changed = !actor->talking || actor->voice != speech.voice || actor->stream != stream;
    enum OfficerRoute route = signals_route(&speech.details);
    if (!changed && route == ROUTE_UNKNOWN)
        route = actor->route;
    if (!changed && route != actor->route)
        changed = signals_role(actor->kind, route, context, actor->extended) != actor->kind;
    actor->route = route;
    const Entry *entry = changed ? catalog_speech(catalog, speech.voice, stream) : NULL;
    uint32_t address = changed ? (entry ? entry->address : UINT32_MAX) : actor->address;
    const Transmission *bound = bound_speech(signals, &speech, address);
    if (changed || (bound && actor->address != bound->request.address)) {
        if (!changed && diagnostic)
            entry = catalog_speech(catalog, speech.voice, stream);
        actor->start = now;
        actor->end = 0;
        actor->call_id = 0;
        actor->lane = -1;
        actor->voice = speech.voice;
        actor->stream = stream;
        actor->address = bound ? bound->request.address : address;
        actor->kind = bound ? bound->kind : entry ? entry->key >> 29 : NPC;
        vise_native_ctx_v1 check = {.arg_count = 2, .args = {ped.low, ped.high}};
        int cop = invoke(api, 0xcc532654bf7ae433ULL, &check, 1) && check.returns[0] <= 1
            ? (int)check.returns[0] : -1;
        if (cop >= 0 && (actor->kind == NPC || actor->kind == OFFICER || (!cop && actor->kind == OFFICER_RADIO)))
            actor->kind = cop ? OFFICER : NPC;
        enum Category role = signals_role(actor->kind, route, context, actor->extended);
        actor->channel_only = (role == OFFICER || role == OFFICER_RADIO) &&
                              (actor->extended || bound ||
                               (role == OFFICER_RADIO && (route == ROUTE_RADIO || role != actor->kind)));
        actor->kind = role;
        if (diagnostic)
            diagnostic("actor t=%llu stream=%08x voice=%08x context=%08x partial=%08x take=%u address=%08x "
                       "cop=%d ambient=%u scripted=%u meters=%.1f library=%u serial=%08x query=%08x "
                       "candidate=%08x source=%s alternate=%08x roster=%s bound=%d role=%u channelOnly=%d radioTag=%s",
                       now, stream, speech.voice, context, speech.partial, speech.take, actor->address, cop,
                       status(api, 0x66f840526f8d374bULL, ped), status(api, 0x338f7b0b33655e72ULL, ped),
                       actor->distance, entry ? entry->key >> 29 : CATEGORY_COUNT, speech.serial, speech.query_hash,
                       audio_candidate(speech.partial, speech.take), speech.query_hash ? "game" : "derived", speech.alternate,
                       actor->extended ? "dispatch" : "nearby", bound != NULL, actor->kind, actor->channel_only,
                       route == ROUTE_UNKNOWN ? "unknown" : route == ROUTE_RADIO ? "1" : "0");
        actor->talking = true;
        changed = true;
    }
    if (diagnostic && (changed || memcmp(&actor->details, &speech.details, sizeof actor->details))) {
        const SpeechDetails *details = &speech.details;
        diagnostic("actor-state t=%llu stream=%08x voice=%08x context=%08x query=%08x serial=%08x channel=%u "
                   "speechType=%u mode=%u audibility=%u phase=%u flags=%08x modifiers=%08x "
                   "allTypes=%08x playingTypes=%08x inclusiveTypes=%08x tagCount=%u tags=%08x,%08x,%08x,%08x",
                   now, stream, speech.voice, context, speech.query_hash, speech.serial,
                   bound ? bound->request.channel : UINT16_MAX, details->type, details->mode,
                   details->audibility, details->phase, details->flags, details->modifiers,
                   details->masks[0], details->masks[1], details->masks[2], details->tag_count,
                   details->tags[0], details->tags[1], details->tags[2], details->tags[3]);
        actor->details = speech.details;
    }
    in_range |= actor->kind == OFFICER || actor->kind == OFFICER_RADIO;
    if (actor->kind == OFFICER && actor->channel_only && signals_output(bound, now)) {
        actor->channel_only = false;
        actor->start = bound->start;
        changed = true;
    }
    if (report && (changed || actor->in_range != in_range))
        report("[ViceSubNative] speech t=%llu voice=%08x context=%08x take=%u stream=%08x meters=%.1f result=%s "
               "partial=%08x address=%08x",
               now, speech.voice, context, speech.take, stream, actor->distance,
               !in_range ? "distant" : actor->address == UINT32_MAX ? "no-caption" :
               actor->kind == OFFICER_RADIO ? "officer-radio" :
               actor->kind == OFFICER && actor->channel_only ? "awaiting-output" : "candidate", speech.partial, actor->address);
    actor->in_range = in_range;
    return in_range && actor->address != UINT32_MAX && !(actor->kind == OFFICER && actor->channel_only) &&
           (!actor->end || now < actor->end);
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
            if (sample.id && playback_same_speech(sample.address, sample.voice, actor->address, actor->voice))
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
                                        .address = actor->address, .voice = actor->voice,
                                        .speaker = speaker, .tracked = actor->channel_only,
                                        .tagged = actor->route == ROUTE_RADIO};
}

void world_sample(const vise_host_api_v1 *api, Playback *player, Catalog *catalog, unsigned radius,
                  const Signals *signals, bool incident, Report report, Report diagnostic)
{
    bool extended = incident && (player->enabled & (1u << OFFICER));
    bool new_binding = false;
    for (unsigned index = 0; index < signals->count; ++index) {
        const Transmission *item = signals->dispatch + index;
        if ((item->kind == OFFICER || item->kind == OFFICER_RADIO) &&
            item->request.stage == BOUND && (player->enabled & (1u << item->kind))) {
            extended = true;
            new_binding |= item->bound > last_scan;
        }
    }
    uint64_t tracked[DISPATCH_ROWS];
    unsigned tracked_count = 0;
    for (unsigned slot = 0; slot < player->call_count; ++slot)
        if (player->calls[slot].tracked)
            tracked[tracked_count++] = player->calls[slot].id;
    player->call_count = 0;
    player->field_count = 0;
    Ped subject = player_ped(api);
    Point origin;
    if (!exists(api, subject) || !coordinates(api, subject, &origin)) {
        count = 0;
        last_scan = 0;
        extended_scan = false;
        memset(speakers, 0, sizeof speakers);
    } else if (!last_scan || player->now - last_scan >= ROSTER_MS || (extended && !extended_scan) || new_binding) {
        scan(api, subject, extended, player->now, diagnostic);
    }
    Actor *selected[2] = {0}, *waiting[ACTOR_LIMIT];
    unsigned length = 0, officers = 0;
    int lanes = player->dual ? 2 : 1;
    for (unsigned index = 0; index < count; ++index) {
        Actor *actor = actors + index;
        bool eligible = sample(api, actor, origin, catalog, radius, player->now, signals, report, diagnostic);
        if (actor->talking && actor->address != UINT32_MAX && (actor->kind == NPC || actor->kind == OFFICER))
            player->field_speech[player->field_count++] =
                (FieldSpeech){.address = actor->address, .voice = actor->voice,
                              .waiting = actor->kind == OFFICER && actor->channel_only};
        if (!eligible || !(player->enabled & (1u << actor->kind))) {
            actor->lane = -1;
            continue;
        }
        if (actor->kind == OFFICER_RADIO) {
            officer_call(player, actor, report);
            continue;
        }
        if (actor->kind != NPC && actor->kind != OFFICER)
            continue;
        if (actor->kind == OFFICER)
            ++officers;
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
    last_scan = 0;
    extended_scan = false;
    objects = (RadioObjects){0};
}
