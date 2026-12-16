#pragma once
#include "audio.h"
#include "world.h"

typedef struct {
    uint64_t first, order;
    uint32_t address;
    unsigned lookups;
} Selection;

typedef struct {
    Request request;
    uint64_t loaded, bound, advanced, order, playing, start, settle;
    uint32_t position, duration;
    unsigned lookups;
    enum Category kind;
    char speaker;
    bool sampled, shown, estimated, linked, scanned, confirmed, displaced;
} Transmission;

typedef struct {
    Selection recent[64];
    Transmission dispatch[DISPATCH_LIMIT];
    unsigned count, estimates, plays, failures, expired;
    uint64_t serial, radio_time, next_search, last_played, displaced_through;
    uint32_t radio_source;
    bool (*find_channels)(Request **, unsigned);
} Signals;

typedef enum CursorState (*ReadCursor)(const Request *, uint32_t *);

void signals_receive(Signals *signals, Catalog *catalog, Request request, uint64_t now, Report report);
void signals_dispatch(Signals *signals, Playback *player, Catalog *catalog, bool incident, ReadCursor read, Report report);
