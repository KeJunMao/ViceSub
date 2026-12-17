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
    bool binding_enabled, selection_enabled, mix_enabled;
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

enum { REQUEST_LIMIT = 256, DISPATCH_LIMIT = 12, CHANNEL_LIMIT = 1280, SPEECH_LIMIT = 64 };
enum AudioMatch { INDEXED, EMPTY_SLOT, UNKNOWN_BANK, BAD_SLOT, UNKNOWN_STEM, UNKNOWN_FORMAT, UNREADABLE };
typedef struct {
    Request request;
    uint32_t flags, signature, entries;
    uint32_t site, format, levels;
    enum AudioMatch match;
    enum Category kind;
} Observation;

typedef struct {
    Request request;
    uint32_t serial, site, voice, partial, take, source_voice, source_partial;
    uint32_t flags, parent_flags;
    uint8_t type, parent_type, group;
    bool selected, verified;
} SpeechEvent;

typedef struct {
    uint32_t voice, partial, position, routing, modes;
    uint16_t bank, index, channel;
    uint16_t low_pass, low_q, high_pass, high_q, source_low, source_high;
    uint16_t sends[4];
} SpeechMix;

typedef struct {
    Observation items[REQUEST_LIMIT];
    SpeechEvent speech[SPEECH_LIMIT];
    SpeechMix mix[SPEECH_LIMIT];
    unsigned count, speech_count, mix_count, dropped;
} Observations;

typedef void (*ChannelReport)(const Observation *sample, uint32_t position, const char *stage);
vise_status_t audio_start(const vise_host_api_v1 *api, const Catalog *catalog, bool trace);
bool audio_monitor(uint64_t now, ChannelReport report);
AudioStats audio_stats(void);
bool audio_find(Request **requests, unsigned length);
enum CursorState audio_cursor(const Request *request, CursorSample *sample);
uint32_t audio_speech(const vise_host_api_v1 *api, vise_native_ctx_v1 *call, Speech *speech);
uint32_t audio_context(uint32_t partial);
uint32_t audio_candidate(uint32_t partial, uint32_t take);
unsigned audio_drain(Request *batch, unsigned *lost, Observations *observations);
void audio_stop(void);
