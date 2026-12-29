#pragma once
#include "catalog.h"

enum { BILINGUAL, CHINESE, ORIGINAL, TRADITIONAL, TRADITIONAL_BILINGUAL, LANGUAGE_COUNT };
enum { DISPATCH_ROWS = 3, NEARBY_LIMIT = 64, ACTOR_LIMIT = NEARBY_LIMIT + 32 };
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
    uint32_t voice;
} DispatchSample;

typedef struct {
    uint64_t id, start;
    uint32_t address, voice;
    char speaker;
    bool tracked, tagged;
} OfficerCall;

typedef struct {
    Recording recording;
    DispatchSample sample, previous;
    uint64_t last_seen;
} DispatchVoice;

typedef struct {
    uint32_t address, voice;
    bool waiting;
} FieldSpeech;

typedef struct {
    Voice voices[2];
    DispatchVoice dispatch[DISPATCH_ROWS];
    OfficerCall calls[DISPATCH_ROWS];
    unsigned call_count;
    FieldSpeech field_speech[ACTOR_LIMIT];
    unsigned field_count;
    uint64_t next_dispatch;
    Recording track;
    uint32_t position;
    uint64_t now, sampled;
    uint32_t enabled;
    unsigned delay, dispatch_hold;
    bool dual;
} Playback;

bool playback_same_speech(uint32_t address, uint32_t voice, uint32_t other_address, uint32_t other_voice);
const FieldSpeech *playback_field(const Playback *player, uint32_t address, uint32_t voice);
bool playback_voice(Playback *player, Catalog *catalog, unsigned slot, uint32_t address, uint64_t start, enum Category role);
void playback_dispatch(Playback *player, Catalog *catalog, const DispatchSample *samples, unsigned count);
void playback_track(Playback *player, Catalog *catalog, uint32_t address, uint32_t position);
Frame playback_frame(const Playback *player, unsigned language);
