#pragma once
#include "audio.h"
#include "playback.h"

typedef void (*Report)(const char *, ...);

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
    bool sampled, shown, estimated, linked, scanned, confirmed, displaced, closing;
    bool mixed, output, waiting_mix;
} Transmission;

typedef struct {
    Selection recent[64];
    Transmission dispatch[DISPATCH_LIMIT];
    unsigned count, estimates, plays, failures, expired;
    uint64_t serial, radio_time, next_search, last_played, displaced_through, last_incident;
    uint32_t radio_source;
    bool allow_unflagged;
    bool (*find_channels)(Request **, unsigned);
    void (*decision)(const Request *, enum Category, uint64_t, const char *);
} Signals;

typedef enum CursorState (*ReadCursor)(const Request *, CursorSample *);

enum OfficerRoute { ROUTE_UNKNOWN, ROUTE_FIELD, ROUTE_RADIO };

enum OfficerRoute signals_route(const SpeechDetails *details);
enum Category signals_role(enum Category kind, enum OfficerRoute route, uint32_t context, bool dispatched);
bool signals_output(const Transmission *item, uint64_t now);
void signals_receive(Signals *signals, Catalog *catalog, Request request, uint64_t now, Report report);
void signals_dispatch(Signals *signals, Playback *player, Catalog *catalog, bool incident, ReadCursor read, Report report);
