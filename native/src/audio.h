#pragma once
#include <vise.h>
#include "catalog.h"

enum Stage { LOOKUP, DATA, PROGRAM_DATA, BOUND };
enum CursorState { CURSOR_IDLE, CURSOR_RUNNING, CURSOR_FINISHED, CURSOR_DETACHED };
enum { CURSOR_MIXED = 1u << 20 };

typedef struct {
    uint32_t position, format;
} CursorSample;

typedef struct {
    uint64_t offset;
    uintptr_t directory;
    uint32_t stream, index, address, query_hash, voice, context;
    enum Stage stage;
    uint16_t bank, channel;
} Request;

typedef struct {
    unsigned calls, succeeded, located, indexed, bound, searches, linked, unavailable, ambiguous;
    unsigned speech_calls, speech_bound;
} AudioStats;

typedef struct {
    uint32_t type, mode, audibility, phase, flags, modifiers;
    uint32_t masks[3];
    uint32_t tags[4], tag_count;
} SpeechDetails;

typedef struct {
    uint32_t voice, alternate, query_hash, partial, take, serial;
    SpeechDetails details;
} Speech;

enum { REQUEST_LIMIT = 256, DISPATCH_LIMIT = 12 };
vise_status_t audio_start(const vise_host_api_v1 *api, const Catalog *catalog);
AudioStats audio_stats(void);
bool audio_find(Request **requests, unsigned length);
enum CursorState audio_cursor(const Request *request, CursorSample *sample);
uint32_t audio_speech(const vise_host_api_v1 *api, vise_native_ctx_v1 *call, Speech *speech);
uint32_t audio_context(uint32_t partial);
uint32_t audio_candidate(uint32_t partial, uint32_t take);
unsigned audio_drain(Request *batch, unsigned *lost);
void audio_stop(void);
