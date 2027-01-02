#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <string.h>
#include "audio.h"

typedef int (*FindChunk)(const void *, int, uint32_t);
typedef int (*FindStream)(const uint32_t *, const uint32_t *, uint32_t);
typedef uintptr_t (*PlayingSpeech)(uintptr_t, uint32_t);
typedef int (*BindWave)(const uint8_t *, const void *);
typedef int (*BindSpeech)(const uint8_t *);
typedef bool (*SelectSpeech)(const uint8_t *, uint32_t, uint32_t, uint32_t, uint32_t, uintptr_t, uintptr_t);
typedef bool (*UpdateSpeech)(const uint8_t *, uint32_t, const uint8_t *);
static void *chunk_original, *stream_original, *speech_original, *bind_original;
static void *bind_speech_original, *select_speech_original, *update_speech_original;
static _Thread_local Speech *query;
static _Thread_local Request *binding;
static uintptr_t image_base, image_size;
static SRWLOCK lock = SRWLOCK_INIT;
static SRWLOCK mix_lock = SRWLOCK_INIT;
static const Catalog *active;
static vise_host_api_v1 hook_api;
static vise_handle_t hook_handles[7];
static Request queue[REQUEST_LIMIT];
static Observations observed;
static bool tracing, binding_enabled, selection_enabled, mix_enabled;
static unsigned count;
static LONG dropped, mix_dropped;
static LONG calls, succeeded, located, indexed, bound;
static LONG speech_calls, speech_bound;
static unsigned searches, linked, unavailable, ambiguous;

static uint32_t game_site(uintptr_t caller)
{
    return caller >= image_base && caller - image_base < image_size ? (uint32_t)(caller - image_base) : 0;
}

static void enqueue(Request request)
{
    if (count < REQUEST_LIMIT)
        queue[count++] = request;
    else
        InterlockedIncrement(&dropped);
}

static Observation identify(Request request, const uint32_t *header, const Bank *bank)
{
    Observation sample = {.request = request, .flags = header[1], .entries = header[2],
                          .kind = CATEGORY_COUNT, .match = UNKNOWN_FORMAT};
    if (header[0] != 0x54414441)
        return sample;
    if (header[1] == 0xff020001 && header[2] && header[2] <= 65535 && header[3] >= 24 + header[2] * 4) {
        sample.match = BAD_SLOT;
        if (request.index >= header[2])
            return sample;
        sample.request.stream = header[4 + request.index] & STREAM_MASK;
        sample.signature = header[3] ^ header[4] ^ header[4 + header[2] / 2] ^ header[3 + header[2]];
        if (!bank) {
            sample.match = UNKNOWN_BANK;
            return sample;
        }
        sample.request.offset = bank->offset;
        Entry entry = active->slots[bank->base + request.index];
        if ((entry.key & STREAM_MASK) != sample.request.stream)
            return sample;
        sample.request.address = entry.address;
        sample.match = entry.address == UINT32_MAX ? EMPTY_SLOT : INDEXED;
        if (sample.match == INDEXED)
            sample.kind = entry.key >> 29;
    } else if (catalog_is_stem(header)) {
        sample.request.stream = header[9] & STREAM_MASK;
        sample.signature = header[5] ^ header[7] ^ header[12] ^ header[13];
        sample.request.address = catalog_stem(active, header);
        sample.match = sample.request.address == UINT32_MAX ? UNKNOWN_STEM : INDEXED;
        sample.kind = RADIO;
    }
    return sample;
}

static void record(const uint32_t *header, const uint32_t *entries, int index, enum Stage stage,
                   uint32_t query_hash, uintptr_t caller)
{
    if (index < 0 || !header)
        return;
    Request request = {.directory = (uintptr_t)header, .address = UINT32_MAX, .index = (uint32_t)index,
                       .stage = stage, .query_hash = query_hash};
    if (stage == LOOKUP) {
        if (header[0] != 0x54414441 || header[1] != 0xff020001 || entries != header + 4 ||
            header[2] > 65535 || request.index >= header[2] || header[3] < 24 + header[2] * 4) {
            if (binding)
                *binding = (Request){.address = UINT32_MAX, .query_hash = query_hash};
            return;
        }
        request.stream = entries[index] & STREAM_MASK;
        if (binding)
            *binding = request;
    }
    if (!TryAcquireSRWLockExclusive(&lock)) {
        InterlockedIncrement(&dropped);
        return;
    }
    const Bank *bank = active ? catalog_bank(active, header, entries) : NULL;
    if (bank && (uint32_t)index < bank->key[0]) {
        request.stream = entries[index] & STREAM_MASK;
        request.offset = bank->offset;
        Entry slot = active->slots[bank->base + index];
        if (request.stream == (slot.key & STREAM_MASK))
            request.address = slot.address;
    } else if (active && stage == DATA && index == 0) {
        request.address = catalog_stem(active, header);
        if (request.address != UINT32_MAX) {
            request.stream = header[9] & STREAM_MASK;
            request.stage = PROGRAM_DATA;
        }
    }
    if (stage == LOOKUP && binding)
        *binding = request;
    if (request.address != UINT32_MAX || (bank && stage == DATA))
        enqueue(request);
    if (tracing && active && (stage == DATA || bank || binding)) {
        if (observed.count == REQUEST_LIMIT)
            ++observed.dropped;
        else if (header[0] == 0x54414441 && (header[1] != 0xff020001 || entries == header + 4)) {
            Observation *item = observed.items + observed.count++;
            *item = identify(request, header, bank);
            item->site = game_site(caller);
        }
    }
    ReleaseSRWLockExclusive(&lock);
}

static int observe(const void *object, int index, uint32_t type)
{
    int result = ((FindChunk)chunk_original)(object, index, type);
    if (result >= 0 && index >= 0 && (type & 255) == 0x55) {
        const uint32_t *header, *entries;
        memcpy(&header, object, sizeof header);
        memcpy(&entries, (const uint8_t *)object + 16, sizeof entries);
        record(header, entries, index, DATA, 0, (uintptr_t)__builtin_return_address(0));
    }
    return result;
}

static int locate(const uint32_t *header, const uint32_t *entries, uint32_t hash)
{
    int index = ((FindStream)stream_original)(header, entries, hash);
    if (index >= 0)
        record(header, entries, index, LOOKUP, hash, (uintptr_t)__builtin_return_address(0));
    return index;
}

enum {
    WAVE_POOL = 0x09af29f8, ACTIVE_MASK = 0x09aeb630, CURSORS = ACTIVE_MASK + 0x23a8,
    BANK_POOL = 0x0a9246e8, BANK_STRIDE = 0x868,
    SOUND_POOLS = 0x0ab73aa0, SOUND_STRIDE = 0x0ab73a88, SOUND_POOL_BYTES = 0x8ad0
};

typedef struct {
    uintptr_t objects;
    uint32_t capacity, stride;
} WavePool;

typedef struct {
    uint32_t reserved, samples, levels, format;
} Cursor;

static int bind_wave(const uint8_t *sound, const void *bank)
{
    Request request = {.address = UINT32_MAX};
    Request *outer = binding;
    binding = &request;
    int result = ((BindWave)bind_original)(sound, bank);
    binding = outer;
    InterlockedIncrement(&calls);
    if (request.directory)
        InterlockedIncrement(&located);
    if (request.address != UINT32_MAX)
        InterlockedIncrement(&indexed);
    if (result == 1)
        InterlockedIncrement(&succeeded);
    if (result != 1 || !sound || request.address == UINT32_MAX)
        return result;
    uint16_t index;
    uint32_t stream;
    memcpy(&request.bank, sound + 0x118, sizeof request.bank);
    memcpy(&index, sound + 0x11a, sizeof index);
    memcpy(&stream, sound + 0x124, sizeof stream);
    memcpy(&request.channel, sound + 0x12e, sizeof request.channel);
    if (index != request.index || (stream & STREAM_MASK) != request.stream ||
        request.bank == UINT16_MAX || request.channel >= CHANNEL_LIMIT)
        return result;
    request.stage = BOUND;
    if (TryAcquireSRWLockExclusive(&lock)) {
        if (active) {
            InterlockedIncrement(&bound);
            enqueue(request);
        }
        ReleaseSRWLockExclusive(&lock);
    } else {
        InterlockedIncrement(&dropped);
    }
    return result;
}

static bool read_audio(uintptr_t address, void *data, size_t size)
{
    return ReadProcessMemory(GetCurrentProcess(), (const void *)address, data, size, NULL) != 0;
}

static void sound_type(uintptr_t sound, uint8_t *type, uint32_t *flags)
{
    uintptr_t definition;
    uint8_t header[5];
    if (read_audio(sound + 0x18, &definition, sizeof definition) && definition &&
        read_audio(definition, header, sizeof header)) {
        *type = header[0];
        memcpy(flags, header + 1, sizeof *flags);
    }
}

static void speech_event(const uint8_t *sound, SpeechEvent event)
{
    memcpy(&event.serial, sound + 0x78, sizeof event.serial);
    memcpy(&event.voice, sound + 0x10c, sizeof event.voice);
    memcpy(&event.partial, sound + 0x110, sizeof event.partial);
    event.group = sound[0x7f] & 31;
    sound_type((uintptr_t)sound, &event.type, &event.flags);
    uint16_t parent;
    memcpy(&parent, sound + 0xe0, sizeof parent);
    uintptr_t pools, objects;
    uint32_t stride;
    if (parent < 2048 && sound[0x7e] < 15 && image_base &&
        read_audio(image_base + SOUND_POOLS, &pools, sizeof pools) && pools &&
        read_audio(image_base + SOUND_STRIDE, &stride, sizeof stride) && stride >= 0x100 && stride <= 0x10000 &&
        read_audio(pools + sound[0x7e] * SOUND_POOL_BYTES + 0x8ab8, &objects, sizeof objects) && objects)
        sound_type(objects + parent * stride, &event.parent_type, &event.parent_flags);
    if (!TryAcquireSRWLockExclusive(&lock)) {
        InterlockedIncrement(&dropped);
        return;
    }
    if (tracing && active) {
        if (observed.speech_count < SPEECH_LIMIT)
            observed.speech[observed.speech_count++] = event;
        else
            ++observed.dropped;
    }
    ReleaseSRWLockExclusive(&lock);
}

static bool select_speech(const uint8_t *sound, uint32_t voice, uint32_t alternate, uint32_t partial,
                          uint32_t take, uintptr_t first, uintptr_t second)
{
    bool result = ((SelectSpeech)select_speech_original)(sound, voice, alternate, partial, take, first, second);
    if (result && tracing && !first)
        speech_event(sound, (SpeechEvent){.selected = true, .site = game_site((uintptr_t)__builtin_return_address(0)),
                     .source_voice = voice, .source_partial = partial, .take = take});
    return result;
}

static bool update_speech(const uint8_t *sound, uint32_t tick, const uint8_t *parameters)
{
    uint16_t child, channel;
    memcpy(&child, sound + 0xb4, sizeof child);
    if (child == UINT16_MAX || !parameters)
        return ((UpdateSpeech)update_speech_original)(sound, tick, parameters);
    memcpy(&channel, sound + 0x126, sizeof channel);
    if (channel < CHANNEL_LIMIT) {
        SpeechMix mix = {.channel = channel};
        memcpy(&mix.bank, sound + 0x108, sizeof mix.bank);
        memcpy(&mix.index, sound + 0x10a, sizeof mix.index);
        memcpy(&mix.voice, sound + 0x10c, sizeof mix.voice);
        memcpy(&mix.partial, sound + 0x110, sizeof mix.partial);
        memcpy(&mix.position, sound + 0x114, sizeof mix.position);
        memcpy(&mix.source_low, sound + 0x94, sizeof mix.source_low);
        memcpy(&mix.source_high, sound + 0x96, sizeof mix.source_high);
        memcpy(&mix.low_pass, parameters + 0x20, sizeof mix.low_pass);
        memcpy(&mix.low_q, parameters + 0x22, sizeof mix.low_q);
        memcpy(&mix.high_pass, parameters + 0x24, sizeof mix.high_pass);
        memcpy(&mix.high_q, parameters + 0x26, sizeof mix.high_q);
        memcpy(mix.sends, parameters + 0x3c, sizeof mix.sends);
        memcpy(&mix.routing, parameters + 0x44, sizeof mix.routing);
        memcpy(&mix.modes, parameters + 0x48, sizeof mix.modes);
        if (TryAcquireSRWLockExclusive(&mix_lock)) {
            if (tracing) {
                if (observed.mix_count < SPEECH_LIMIT)
                    observed.mix[observed.mix_count++] = mix;
                else
                    InterlockedIncrement(&mix_dropped);
            }
            ReleaseSRWLockExclusive(&mix_lock);
        } else {
            InterlockedIncrement(&mix_dropped);
        }
    }
    return ((UpdateSpeech)update_speech_original)(sound, tick, parameters);
}

static int bind_speech(const uint8_t *sound)
{
    Request request = {.address = UINT32_MAX};
    Request *outer = binding;
    binding = &request;
    int result = ((BindSpeech)bind_speech_original)(sound);
    binding = outer;
    InterlockedIncrement(&speech_calls);
    if (result != 1)
        return result;
    uint16_t index;
    memcpy(&request.bank, sound + 0x108, sizeof request.bank);
    memcpy(&index, sound + 0x10a, sizeof index);
    memcpy(&request.channel, sound + 0x126, sizeof request.channel);
    if (request.bank > INT16_MAX || request.channel >= CHANNEL_LIMIT)
        return result;
    bool verified = request.directory && index == request.index &&
                    (request.query_hash & STREAM_MASK) == request.stream;
    request.stage = BOUND;
    if (verified && request.address != UINT32_MAX) {
        uint32_t partial;
        memcpy(&request.voice, sound + 0x10c, sizeof request.voice);
        memcpy(&partial, sound + 0x110, sizeof partial);
        request.context = audio_context(partial);
        if (TryAcquireSRWLockExclusive(&lock)) {
            if (active) {
                InterlockedIncrement(&speech_bound);
                enqueue(request);
            }
            ReleaseSRWLockExclusive(&lock);
        } else {
            InterlockedIncrement(&dropped);
        }
    } else {
        request.index = index;
        request.address = UINT32_MAX;
    }
    if (tracing)
        speech_event(sound, (SpeechEvent){.request = request, .verified = verified,
                     .site = game_site((uintptr_t)__builtin_return_address(0))});
    return result;
}

static bool wave_pool(WavePool *pool)
{
    return image_base && read_audio(image_base + WAVE_POOL, pool, sizeof *pool) &&
           pool->objects && pool->capacity && pool->capacity <= CHANNEL_LIMIT &&
           pool->stride >= 0xc0 && pool->stride <= 0x10000;
}

static bool matches_directory(const Request *request, uintptr_t directory)
{
    uint32_t stream;
    if (!directory || !read_audio(directory + 16 + request->index * 4, &stream, sizeof stream) ||
        (stream & STREAM_MASK) != request->stream)
        return false;
    if (directory == request->directory)
        return true;
    static uint32_t copy[65535 + 6];
    if (!read_audio(directory, copy, 16) || copy[0] != 0x54414441 || copy[1] != 0xff020001 ||
        copy[2] <= request->index || copy[2] > 65535)
        return false;
    unsigned words = copy[2] + 6;
    if (!read_audio(directory, copy, words * sizeof *copy) || copy[2] != words - 6)
        return false;
    AcquireSRWLockShared(&lock);
    const Bank *bank = active ? catalog_bank(active, copy, copy + 4) : NULL;
    bool matched = bank && bank->offset == request->offset && (copy[4 + request->index] & STREAM_MASK) == request->stream;
    ReleaseSRWLockShared(&lock);
    return matched;
}

bool audio_find(Request **requests, unsigned length)
{
    static uint8_t waves[32 * 1024];
    Request matches[DISPATCH_LIMIT];
    unsigned hits[DISPATCH_LIMIT] = {0};
    WavePool pool;
    uintptr_t banks;
    uint32_t mask[CHANNEL_LIMIT / 32];
    ++searches;
    if (!length || length > DISPATCH_LIMIT || !wave_pool(&pool) || pool.stride > 1024 ||
        !read_audio(image_base + BANK_POOL, &banks, sizeof banks) || !banks ||
        !read_audio(image_base + ACTIVE_MASK, mask, sizeof mask)) {
        ++unavailable;
        return false;
    }
    for (unsigned base = 0; base < pool.capacity; base += 32) {
        uint32_t bits = mask[base / 32];
        if (!bits)
            continue;
        unsigned slots = pool.capacity - base < 32 ? pool.capacity - base : 32;
        if (!read_audio(pool.objects + base * pool.stride, waves, slots * pool.stride))
            continue;
        for (unsigned slot = 0; slot < slots; ++slot) {
            if (!(bits & (1u << slot)))
                continue;
            uint16_t pair[2];
            memcpy(pair, waves + slot * pool.stride + 0x68, sizeof pair);
            if (pair[0] > INT16_MAX)
                continue;
            for (unsigned index = 0; index < length; ++index) {
                Request match = *requests[index];
                if (pair[1] != match.index || hits[index] > 1)
                    continue;
                uintptr_t resource, directory;
                if (!read_audio(banks + pair[0] * BANK_STRIDE + 8, &resource, sizeof resource) || !resource ||
                    !read_audio(resource + 0x30, &directory, sizeof directory) || !matches_directory(&match, directory))
                    continue;
                match.stage = BOUND;
                match.channel = (uint16_t)(base + slot);
                match.bank = pair[0];
                CursorSample sample;
                if (audio_cursor(&match, &sample) != CURSOR_RUNNING || !sample.position)
                    continue;
                matches[index] = match;
                ++hits[index];
            }
        }
    }
    for (unsigned index = 0; index < length; ++index) {
        if (hits[index] == 1) {
            *requests[index] = matches[index];
            ++linked;
        } else if (hits[index] > 1) {
            ++ambiguous;
        }
    }
    return true;
}

static enum CursorState cursor_time(Cursor cursor, uint32_t *position)
{
    if (cursor.samples == UINT32_MAX)
        return CURSOR_FINISHED;
    unsigned rate = cursor.format & 0xffff, channels = (cursor.format >> 16) & 3;
    if (!(cursor.format & (1u << 19)) || !cursor.samples || !channels || rate < 8000)
        return CURSOR_IDLE;
    *position = (uint32_t)((uint64_t)cursor.samples * 1000 / (rate * channels));
    return CURSOR_RUNNING;
}

enum CursorState audio_cursor(const Request *request, CursorSample *sample)
{
    WavePool pool;
    Cursor cursor;
    uint32_t mask;
    unsigned slot = request->channel;
    if (!wave_pool(&pool) || slot >= pool.capacity ||
        !read_audio(image_base + ACTIVE_MASK + (slot / 32) * 4, &mask, sizeof mask) ||
        !(mask & (1u << (slot % 32))))
        return CURSOR_DETACHED;
    uintptr_t identity = pool.objects + slot * pool.stride + 0x68;
    uint16_t pair[2];
    if (!read_audio(identity, pair, sizeof pair) || pair[0] != request->bank || pair[1] != request->index ||
        !read_audio(image_base + CURSORS + slot * sizeof cursor, &cursor, sizeof cursor) ||
        !read_audio(identity, pair, sizeof pair) || pair[0] != request->bank || pair[1] != request->index)
        return CURSOR_DETACHED;
    sample->format = cursor.format;
    return cursor_time(cursor, &sample->position);
}

static Observation inspect_channel(uintptr_t banks, Request request)
{
    static uint32_t header[65535 + 6];
    Observation missing = {.request = request, .match = UNREADABLE, .kind = CATEGORY_COUNT};
    uintptr_t resource, directory;
    if (!read_audio(banks + request.bank * BANK_STRIDE + 8, &resource, sizeof resource) || !resource ||
        !read_audio(resource + 0x30, &directory, sizeof directory) || !directory ||
        !read_audio(directory, header, 16) || header[0] != 0x54414441)
        return missing;
    uint32_t flags = header[1], entries = header[2];
    unsigned words = 4;
    if (flags == 0xff020001 && entries && entries <= 65535)
        words = entries + 6;
    if (flags == 0xff250001 && entries == 2)
        words = 14;
    if (!read_audio(directory, header, words * sizeof *header) || header[0] != 0x54414441 ||
        header[1] != flags || header[2] != entries)
        return missing;
    return identify(request, header, catalog_bank(active, header, header + 4));
}

typedef struct {
    Observation sample;
    uint32_t position;
    uint64_t reported;
    bool advanced;
} WatchedChannel;

static WatchedChannel watched[CHANNEL_LIMIT];

bool audio_monitor(uint64_t now, ChannelReport report)
{
    static uint8_t waves[32 * 1024];
    static Cursor cursors[CHANNEL_LIMIT];
    WavePool pool;
    uintptr_t banks;
    uint32_t mask[CHANNEL_LIMIT / 32];
    if (!tracing || !active || !wave_pool(&pool) || pool.stride > 1024 ||
        !read_audio(image_base + BANK_POOL, &banks, sizeof banks) || !banks ||
        !read_audio(image_base + ACTIVE_MASK, mask, sizeof mask) ||
        !read_audio(image_base + CURSORS, cursors, pool.capacity * sizeof *cursors))
        return false;
    for (unsigned base = 0; base < pool.capacity; base += 32) {
        uint32_t bits = mask[base / 32];
        unsigned slots = min(32u, pool.capacity - base);
        if (bits && !read_audio(pool.objects + base * pool.stride, waves, slots * pool.stride))
            return false;
        for (unsigned slot = 0; slot < slots; ++slot) {
            unsigned channel = base + slot;
            WatchedChannel *item = watched + channel;
            uint32_t position = 0;
            uint16_t pair[2] = {UINT16_MAX, 0};
            if (bits & (1u << slot))
                memcpy(pair, waves + slot * pool.stride + 0x68, sizeof pair);
            bool running = pair[0] <= INT16_MAX && cursor_time(cursors[channel], &position) == CURSOR_RUNNING && position;
            Request previous = item->sample.request;
            if (item->position && (!running || pair[0] != previous.bank || pair[1] != previous.index ||
                                   position < item->position)) {
                if (item->advanced && item->sample.match != UNKNOWN_FORMAT && item->sample.match != UNREADABLE)
                    report(&item->sample, item->position, "lost");
                *item = (WatchedChannel){0};
            }
            if (!running)
                continue;
            if (!item->position) {
                Request request = {.bank = pair[0], .index = pair[1], .channel = (uint16_t)channel,
                                   .stage = BOUND, .address = UINT32_MAX};
                item->sample = inspect_channel(banks, request);
                CursorSample sample;
                if (audio_cursor(&request, &sample) != CURSOR_RUNNING || !sample.position)
                    continue;
                position = sample.position;
                item->sample.format = sample.format;
                item->sample.levels = cursors[channel].levels;
                report(&item->sample, position, "sample");
                item->reported = now;
            } else if (position > item->position && (!item->advanced || now - item->reported >= 2000 ||
                       (item->sample.kind >= OFFICER && item->sample.kind <= OFFICER_RADIO &&
                        ((item->sample.format ^ cursors[channel].format) & CURSOR_MIXED)))) {
                if (item->sample.match == UNREADABLE)
                    item->sample = inspect_channel(banks, previous);
                item->sample.format = cursors[channel].format;
                item->sample.levels = cursors[channel].levels;
                report(&item->sample, position, item->advanced ? "progress" : "advanced");
                item->advanced = true;
                item->reported = now;
            }
            item->position = position;
        }
    }
    return true;
}

static SpeechDetails speech_details(uintptr_t component, uintptr_t object, uintptr_t data)
{
    SpeechDetails details = {.type = UINT32_MAX, .phase = UINT32_MAX};
    uint32_t attributes[10];
    size_t tag_bytes = sizeof details.tags + sizeof details.tag_count;
    if (read_audio(object + 0x288, attributes, tracing ? sizeof attributes : tag_bytes)) {
        if (attributes[4] <= sizeof details.tags / sizeof *details.tags) {
            details.tag_count = attributes[4];
            memcpy(details.tags, attributes, details.tag_count * sizeof *details.tags);
        }
        if (tracing)
            details.flags = attributes[9];
    }
    if (!tracing)
        return details;
    uint32_t fields[9];
    if (read_audio(object + 0x1f4, fields, sizeof fields)) {
        details.type = fields[0];
        details.mode = fields[2];
        details.audibility = fields[3];
        details.phase = fields[8];
    }
    read_audio(component + 0x50, details.masks, sizeof details.masks);
    read_audio(data + 0xa8c, &details.modifiers, sizeof details.modifiers);
    return details;
}

static uintptr_t current(uintptr_t component, uint32_t flags)
{
    uintptr_t object = ((PlayingSpeech)speech_original)(component, flags);
    if (query && object) {
        uintptr_t data = 0;
        Speech value = {0};
        if (read_audio(object + 0x1c8, &data, sizeof data) && data &&
            read_audio(data + 0xa30, &value, offsetof(Speech, serial))) {
            if (tracing)
                read_audio(data + 0x1c8, &value.serial, sizeof value.serial);
            value.details = speech_details(component, object, data);
            *query = value;
        }
    }
    return object;
}

uint32_t audio_context(uint32_t value)
{
    value *= 9;
    return (value ^ (value >> 11)) * 32769;
}

uint32_t audio_speech(const vise_host_api_v1 *api, vise_native_ctx_v1 *call, Speech *speech)
{
    *speech = (Speech){0};
    query = speech;
    vise_status_t status = api->invoke_native(api->ctx, 0x56c92433b5671dd7ULL, call);
    query = NULL;
    if (speech->query_hash == UINT32_MAX)
        speech->query_hash = 0;
    if (status != VISE_OK || !call->return_count || !speech->voice || !speech->partial ||
        (!speech->query_hash && (!speech->take || speech->take > 9999)) ||
        (uint32_t)call->returns[0] != audio_context(speech->partial))
        return 0;
    return (uint32_t)call->returns[0];
}

uint32_t audio_candidate(uint32_t partial, uint32_t take)
{
    if (!partial || !take || take > 9999)
        return 0;
    char suffix[16];
    snprintf(suffix, sizeof suffix, "_%02u", take);
    uint32_t hash = partial;
    for (const char *cursor = suffix; *cursor; ++cursor) {
        hash = (hash + (unsigned char)*cursor) * 1025;
        hash ^= hash >> 6;
    }
    return audio_context(hash) & STREAM_MASK;
}

vise_status_t audio_start(const vise_host_api_v1 *api, const Catalog *catalog, bool trace)
{
    vise_target_image_info_v1 image = {.size = sizeof image};
    if (!api->target_image || !api->register_hook || !api->unregister_hook ||
        api->target_image(api->ctx, &image) != VISE_OK)
        return VISE_ERR_NOT_SUPPORTED;
    // The runner can map 1.0.2.1 with an extra 24 KiB beyond the on-disk image.
    if (!image.base_address || image.coff_timestamp != 0x6af783d4 ||
        (image.image_size != 0xb06d000 && image.image_size != 0xb073000) ||
        !image.build.data || image.build.len != 7 || memcmp(image.build.data, "1.0.2.1", 7)) {
        char message[192];
        snprintf(message, sizeof message, "[ViceSubNative] Unsupported game image build=%.*s size=0x%llx timestamp=0x%08x",
                 (int)min(image.build.len, 32), image.build.data ? image.build.data : "",
                 (unsigned long long)image.image_size, image.coff_timestamp);
        api->log(api->ctx, VISE_LOG_INFO, (vise_str_view_t){message, strlen(message)});
        return VISE_ERR_NOT_SUPPORTED;
    }
    static const uint8_t expected[] = {
        0x41, 0x57, 0x41, 0x56, 0x41, 0x54, 0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x30, 0x4c, 0x8b
    };
    static const uint8_t lookup_bytes[] = {
        0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x20, 0x44, 0x89, 0xc6, 0x48, 0x89, 0xd7, 0x48, 0x89, 0xcb
    };
    static const uint8_t speech_bytes[] = {
        0x41, 0x57, 0x41, 0x56, 0x41, 0x55, 0x41, 0x54, 0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x28
    };
    static const uint8_t bind_bytes[] = {
        0x41, 0x57, 0x41, 0x56, 0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x68, 0xc5, 0xf9, 0x29, 0x7c
    };
    static const uint8_t speech_bind_bytes[] = {
        0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x40, 0x0f, 0xb7, 0x81, 0x28, 0x01, 0x00, 0x00, 0x48, 0x89
    };
    static const uint8_t select_bytes[] = {
        0x41, 0x57, 0x41, 0x56, 0x41, 0x54, 0x56, 0x57, 0x55, 0x53, 0x48, 0x81, 0xec, 0xd0, 0x00, 0x00
    };
    static const uint8_t update_bytes[] = {
        0x41, 0x56, 0x56, 0x57, 0x53, 0x48, 0x81, 0xec, 0x88, 0x00, 0x00, 0x00, 0x0f, 0xb7, 0x81, 0xb4
    };
    vise_hook_desc_v1 hooks[] = {
        {.size = sizeof(vise_hook_desc_v1), .target_rva = 0x04f13310, .detour = (void *)observe,
         .original = &chunk_original, .expected = expected, .expected_len = sizeof expected},
        {.size = sizeof(vise_hook_desc_v1), .target_rva = 0x04fffb00, .detour = (void *)locate,
         .original = &stream_original, .expected = lookup_bytes, .expected_len = sizeof lookup_bytes},
        {.size = sizeof(vise_hook_desc_v1), .target_rva = 0x051dc3c0, .detour = (void *)current,
         .original = &speech_original, .expected = speech_bytes, .expected_len = sizeof speech_bytes},
        {.size = sizeof(vise_hook_desc_v1), .target_rva = 0x04fff770, .detour = (void *)bind_wave,
         .original = &bind_original, .expected = bind_bytes, .expected_len = sizeof bind_bytes},
        {.size = sizeof(vise_hook_desc_v1), .target_rva = 0x043d29d0, .detour = (void *)bind_speech,
         .original = &bind_speech_original, .expected = speech_bind_bytes, .expected_len = sizeof speech_bind_bytes},
        {.size = sizeof(vise_hook_desc_v1), .target_rva = 0x043d2b80, .detour = (void *)select_speech,
         .original = &select_speech_original, .expected = select_bytes, .expected_len = sizeof select_bytes},
        {.size = sizeof(vise_hook_desc_v1), .target_rva = 0x020d7b90, .detour = (void *)update_speech,
         .original = &update_speech_original, .expected = update_bytes, .expected_len = sizeof update_bytes}
    };
    _Static_assert(sizeof hooks / sizeof *hooks == sizeof hook_handles / sizeof *hook_handles,
                   "Each audio observer needs a handle");
    memset(hook_handles, 0, sizeof hook_handles);
    hook_api = *api;
    InterlockedExchange(&dropped, 0);
    InterlockedExchange(&calls, 0);
    InterlockedExchange(&succeeded, 0);
    InterlockedExchange(&located, 0);
    InterlockedExchange(&indexed, 0);
    InterlockedExchange(&bound, 0);
    InterlockedExchange(&speech_calls, 0);
    InterlockedExchange(&speech_bound, 0);
    searches = linked = unavailable = ambiguous = 0;
    AcquireSRWLockExclusive(&lock);
    active = catalog;
    tracing = trace;
    image_base = image.base_address;
    image_size = image.image_size;
    count = 0;
    ReleaseSRWLockExclusive(&lock);
    for (unsigned index = 0; index < sizeof hooks / sizeof *hooks; ++index) {
        bool diagnostic = hooks[index].original == &select_speech_original ||
                          hooks[index].original == &update_speech_original;
        if (!trace && diagnostic)
            continue;
        vise_status_t status = api->register_hook(api->ctx, &hooks[index], &hook_handles[index]);
        if (status != VISE_OK) {
            if (hooks[index].original == &bind_original || hooks[index].original == &bind_speech_original || diagnostic) {
                hook_handles[index] = (vise_handle_t){0};
                char message[128];
                snprintf(message, sizeof message, "[ViceSubNative] Optional audio observer %08llx unavailable",
                         (unsigned long long)hooks[index].target_rva);
                api->log(api->ctx, VISE_LOG_INFO, (vise_str_view_t){message, strlen(message)});
                continue;
            }
            audio_stop();
            return status;
        }
        if (hooks[index].original == &bind_speech_original)
            binding_enabled = true;
        if (hooks[index].original == &select_speech_original)
            selection_enabled = true;
        if (hooks[index].original == &update_speech_original)
            mix_enabled = true;
    }
    return VISE_OK;
}

AudioStats audio_stats(void)
{
    return (AudioStats){
        .calls = InterlockedCompareExchange(&calls, 0, 0),
        .succeeded = InterlockedCompareExchange(&succeeded, 0, 0),
        .located = InterlockedCompareExchange(&located, 0, 0),
        .indexed = InterlockedCompareExchange(&indexed, 0, 0),
        .bound = InterlockedCompareExchange(&bound, 0, 0),
        .speech_calls = InterlockedCompareExchange(&speech_calls, 0, 0),
        .speech_bound = InterlockedCompareExchange(&speech_bound, 0, 0),
        .binding_enabled = binding_enabled, .selection_enabled = selection_enabled,
        .mix_enabled = mix_enabled,
        .searches = searches, .linked = linked, .unavailable = unavailable, .ambiguous = ambiguous
    };
}

unsigned audio_drain(Request *batch, unsigned *lost, Observations *observations)
{
    AcquireSRWLockExclusive(&lock);
    unsigned length = count;
    memcpy(batch, queue, length * sizeof *queue);
    count = 0;
    if (observations) {
        observations->count = observed.count;
        observations->speech_count = observed.speech_count;
        observations->dropped = observed.dropped;
        memcpy(observations->items, observed.items, observed.count * sizeof *observed.items);
        memcpy(observations->speech, observed.speech, observed.speech_count * sizeof *observed.speech);
        observed.count = observed.speech_count = observed.dropped = 0;
    }
    ReleaseSRWLockExclusive(&lock);
    if (observations) {
        AcquireSRWLockExclusive(&mix_lock);
        observations->mix_count = observed.mix_count;
        memcpy(observations->mix, observed.mix, observed.mix_count * sizeof *observed.mix);
        observed.mix_count = 0;
        observations->dropped += (unsigned)InterlockedExchange(&mix_dropped, 0);
        ReleaseSRWLockExclusive(&mix_lock);
    }
    *lost = (unsigned)InterlockedExchange(&dropped, 0);
    return length;
}

void audio_stop(void)
{
    if (hook_api.unregister_hook) {
        for (unsigned index = sizeof hook_handles / sizeof *hook_handles; index > 0; --index) {
            if (vise_handle_valid(hook_handles[index - 1]))
                hook_api.unregister_hook(hook_api.ctx, hook_handles[index - 1]);
        }
    }
    memset(hook_handles, 0, sizeof hook_handles);
    hook_api = (vise_host_api_v1){0};
    AcquireSRWLockExclusive(&lock);
    AcquireSRWLockExclusive(&mix_lock);
    active = NULL;
    tracing = false;
    binding_enabled = selection_enabled = mix_enabled = false;
    observed.count = observed.speech_count = observed.mix_count = observed.dropped = 0;
    InterlockedExchange(&mix_dropped, 0);
    ReleaseSRWLockExclusive(&mix_lock);
    memset(watched, 0, sizeof watched);
    image_base = image_size = 0;
    count = 0;
    ReleaseSRWLockExclusive(&lock);
}
