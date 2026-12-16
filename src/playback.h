#pragma once
#include "catalog.h"

enum { BILINGUAL, CHINESE, ORIGINAL };
enum { DISPATCH_ROWS = 3 };
enum { PRIMARY, SECONDARY, DISPATCH, PROGRAM = DISPATCH + DISPATCH_ROWS, LEAVING, PREVIOUS, ACTIVE, UPCOMING, LANE_COUNT };

typedef struct {
    char zh[MAX_TEXT], original[MAX_TEXT];
    char speaker, partner;
    enum Category kind;
    unsigned language;
    float alpha;
} Caption;

typedef struct {
    Caption lines[LANE_COUNT];
    uint64_t dispatch_ids[DISPATCH_ROWS];
    float shift;
} Frame;

typedef struct {
    Recording recording;
    uint64_t start, end;
    char speaker;
} Voice;

typedef struct {
    uint64_t id;
    uint32_t address, position;
    char speaker;
} DispatchSample;

typedef struct {
    uint64_t id, start;
    uint32_t address;
    char speaker;
    bool tracked;
} OfficerCall;

typedef struct {
    Recording recording;
    DispatchSample sample;
} DispatchVoice;

typedef struct {
    Voice voices[2];
    DispatchVoice dispatch[DISPATCH_ROWS];
    OfficerCall calls[DISPATCH_ROWS];
    unsigned call_count;
    uint64_t next_dispatch;
    Recording track;
    uint32_t position;
    uint64_t now, sampled;
    uint32_t enabled;
    unsigned delay;
    bool dual;
} Playback;

bool playback_voice(Playback *player, Catalog *catalog, unsigned slot, uint32_t address, uint64_t start, enum Category role);
void playback_dispatch(Playback *player, Catalog *catalog, const DispatchSample *samples, unsigned count);
void playback_track(Playback *player, Catalog *catalog, uint32_t address, uint32_t position);
Frame playback_frame(const Playback *player, unsigned language);
