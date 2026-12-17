#pragma once
#include <stdbool.h>
#include <stdint.h>
#include <stddef.h>

enum { BLOCK_BYTES = 262144, MAX_CUES = 4096, MAX_TEXT = 2048 };
enum Category { NPC, OFFICER, CENTRAL, HELI, AVIATION, OFFICER_RADIO, RADIO, MUSIC, CATEGORY_COUNT };
enum { STREAM_MASK = 0x1fffffff };

typedef struct {
    uint32_t key[7], base;
    uint64_t offset;
} Bank;

typedef struct {
    uint32_t key, address;
} Entry;

enum ProgramMode { STEM, PODCAST, SPEECH };
enum ProgramMatch { PROGRAM_OK, NO_DURATION, OTHER_STATION, NEED_SOURCE, MANY_PROGRAMS, REJECT_PODCAST };
typedef struct {
    uint32_t stream, signature, duration, station, mode, address;
} Program;

typedef struct {
    const uint8_t *view, *payload;
    const Bank *banks;
    const Entry *slots, *tracks, *voices;
    const Program *programs;
    const uint32_t *blocks;
    uint32_t bank_count, slot_count, track_count, block_count, voice_count, program_count;
    void *decoder;
} Catalog;

typedef struct {
    uint32_t start, end;
    uint16_t zh_size, original_size;
    const char *zh, *original;
} Cue;

typedef struct {
    uint32_t address, duration;
    uint16_t count;
    enum Category kind;
    Cue cues[MAX_CUES];
    uint8_t bytes[BLOCK_BYTES];
} Recording;

bool catalog_open(Catalog *catalog, const wchar_t *path);
void catalog_close(Catalog *catalog);
const Bank *catalog_bank(const Catalog *catalog, const uint32_t *header, const uint32_t *entries);
uint32_t catalog_track(const Catalog *catalog, uint32_t hash);
const Entry *catalog_speech(const Catalog *catalog, uint32_t voice, uint32_t stream);
uint32_t catalog_stem(const Catalog *catalog, const uint32_t *header);
bool catalog_is_stem(const uint32_t *header);
const Program *catalog_resolve(const Catalog *catalog, uint32_t station, uint32_t duration, uint32_t source,
                               enum ProgramMatch *match);
const Program *catalog_program(const Catalog *catalog, uint32_t station, uint32_t duration, uint32_t source);
bool catalog_read(Catalog *catalog, uint32_t address, Recording *recording);
const Cue *recording_cue(const Recording *recording, uint32_t position);
int recording_index(const Recording *recording, uint32_t position);
