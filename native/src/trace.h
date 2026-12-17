#pragma once
#include "world.h"

typedef struct {
    enum ProgramMatch match;
    uint32_t station, track, entity, song, source, recent, candidate, address;
    NearbyRadio receiver;
    uint32_t player_station;
    unsigned radius;
    float clock, length;
    int equipped;
    bool vehicle, on, started, retuning, search, law;
    bool valid, unavailable, tuned, left_vehicle, waiting, decoded, podcast;
} RadioTrace;

enum { TRACE_ROWS = 8, TRACE_CHARS = 128 };
typedef struct {
    wchar_t rows[TRACE_ROWS][TRACE_CHARS];
    bool enabled, visible, warning;
} TraceView;

typedef struct {
    uint64_t time;
    unsigned expected, painted, disabled;
} PaintTrace;

bool trace_open(const wchar_t *root);
void trace_write(const char *format, ...);
void trace_input(unsigned key, const Playback *player, const Frame *live);
void trace_radio(uint64_t now, RadioTrace radio);
void trace_decision(const Request *request, enum Category kind, uint64_t now, const char *reason);
void trace_audio(uint64_t now, const Observations *samples, unsigned lost);
void trace_frame(TraceView *view, const Signals *signals, const Playback *player, const Frame *live,
                 bool incident, bool visible, bool editing, PaintTrace paint);
void trace_close(void);
