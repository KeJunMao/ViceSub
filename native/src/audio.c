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
static void *chunk_original, *stream_original, *speech_original, *bind_original;
static void *bind_speech_original;
static _Thread_local Speech *query;
static _Thread_local Request *binding;
static uintptr_t image_base;
static SRWLOCK lock = SRWLOCK_INIT;
static const Catalog *active;
static Request queue[REQUEST_LIMIT];
static unsigned count;
static LONG dropped;
static LONG calls, succeeded, located, indexed, bound;
static LONG speech_calls, speech_bound;
static unsigned searches, linked, unavailable, ambiguous;

static void enqueue(Request request)
{
    if (count < REQUEST_LIMIT)
        queue[count++] = request;
    else
        InterlockedIncrement(&dropped);
}

static void record(const uint32_t *header, const uint32_t *entries, int index, enum Stage stage,
                   uint32_t query_hash)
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
    ReleaseSRWLockExclusive(&lock);
}

static int observe(const void *object, int index, uint32_t type)
{
    int result = ((FindChunk)chunk_original)(object, index, type);
    if (result >= 0 && index >= 0 && (type & 255) == 0x55) {
        const uint32_t *header, *entries;
        memcpy(&header, object, sizeof header);
        memcpy(&entries, (const uint8_t *)object + 16, sizeof entries);
        record(header, entries, index, DATA, 0);
    }
    return result;
}

static int locate(const uint32_t *header, const uint32_t *entries, uint32_t hash)
{
    int index = ((FindStream)stream_original)(header, entries, hash);
    if (index >= 0)
        record(header, entries, index, LOOKUP, hash);
    return index;
}

enum {
    CHANNEL_LIMIT = 1280, WAVE_POOL = 0x09af29f8, ACTIVE_MASK = 0x09aeb630, CURSORS = ACTIVE_MASK + 0x23a8,
    BANK_POOL = 0x0a9246e8, BANK_STRIDE = 0x868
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
    if (result != 1 || request.address == UINT32_MAX)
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
    }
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
    if (!active || !read_audio(directory, copy, 16) || copy[0] != 0x54414441 || copy[1] != 0xff020001 ||
        copy[2] <= request->index || copy[2] > 65535)
        return false;
    unsigned words = copy[2] + 6;
    if (!read_audio(directory, copy, words * sizeof *copy) || copy[2] != words - 6)
        return false;
    const Bank *bank = catalog_bank(active, copy, copy + 4);
    return bank && bank->offset == request->offset && (copy[4 + request->index] & STREAM_MASK) == request->stream;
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

static SpeechDetails speech_details(uintptr_t object)
{
    SpeechDetails details = {.type = UINT32_MAX, .phase = UINT32_MAX};
    uint32_t attributes[5];
    if (read_audio(object + 0x288, attributes, sizeof attributes)) {
        if (attributes[4] <= sizeof details.tags / sizeof *details.tags) {
            details.tag_count = attributes[4];
            memcpy(details.tags, attributes, details.tag_count * sizeof *details.tags);
        }
    }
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
            value.details = speech_details(object);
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

vise_status_t audio_start(const vise_host_api_v1 *api, const Catalog *catalog)
{
    vise_target_image_info_v1 image = {.size = sizeof image};
    if (!api->target_image || !api->register_hook || !api->unregister_hook ||
        api->target_image(api->ctx, &image) != VISE_OK || image.coff_timestamp != 0x6af783d4 ||
        !image.base_address || image.image_size != 0xb06d000 || image.build.len != 7 ||
        memcmp(image.build.data, "1.0.2.1", 7))
        return VISE_ERR_NOT_SUPPORTED;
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
         .original = &bind_speech_original, .expected = speech_bind_bytes, .expected_len = sizeof speech_bind_bytes}
    };
    vise_handle_t handles[sizeof hooks / sizeof *hooks] = {0};
    active = catalog;
    image_base = image.base_address;
    for (unsigned index = 0; index < sizeof hooks / sizeof *hooks; ++index) {
        vise_status_t status = api->register_hook(api->ctx, &hooks[index], &handles[index]);
        if (status != VISE_OK) {
            if (hooks[index].original == &bind_original || hooks[index].original == &bind_speech_original) {
                char message[128];
                snprintf(message, sizeof message, "[ViceSubNative] Optional audio observer %08llx unavailable",
                         (unsigned long long)hooks[index].target_rva);
                api->log(api->ctx, VISE_LOG_INFO, (vise_str_view_t){message, strlen(message)});
                continue;
            }
            while (index)
                api->unregister_hook(api->ctx, handles[--index]);
            audio_stop();
            return status;
        }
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
        .searches = searches, .linked = linked, .unavailable = unavailable, .ambiguous = ambiguous
    };
}

unsigned audio_drain(Request *batch, unsigned *lost)
{
    AcquireSRWLockExclusive(&lock);
    unsigned length = count;
    memcpy(batch, queue, length * sizeof *queue);
    count = 0;
    ReleaseSRWLockExclusive(&lock);
    *lost = (unsigned)InterlockedExchange(&dropped, 0);
    return length;
}

void audio_stop(void)
{
    AcquireSRWLockExclusive(&lock);
    active = NULL;
    image_base = 0;
    count = 0;
    ReleaseSRWLockExclusive(&lock);
}
