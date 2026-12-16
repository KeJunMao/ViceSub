#pragma once
#include <vise.h>
#include "catalog.h"

enum Stage { LOOKUP, DATA, PROGRAM_DATA, BOUND };
enum CursorState { CURSOR_IDLE, CURSOR_RUNNING, CURSOR_FINISHED, CURSOR_DETACHED };

typedef struct {
    uint64_t offset;
    uintptr_t directory;
    uint32_t stream, index, address;
    enum Stage stage;
    uint16_t bank, channel;
} Request;

typedef struct {
    unsigned calls, succeeded, located, indexed, bound, searches, linked, unavailable, ambiguous;
} AudioStats;

typedef struct {
    uint32_t voice, reserved[2], partial, take;
} Speech;

enum { REQUEST_LIMIT = 256, DISPATCH_LIMIT = 12 };
vise_status_t audio_start(const vise_host_api_v1 *api, const Catalog *catalog);
AudioStats audio_stats(void);
bool audio_find(Request **requests, unsigned length);
enum CursorState audio_cursor(const Request *request, uint32_t *position);
uint32_t audio_speech(const vise_host_api_v1 *api, vise_native_ctx_v1 *call, Speech *speech);
uint32_t audio_stream(const Speech *speech);
unsigned audio_drain(Request *batch, unsigned *lost);
void audio_stop(void);
