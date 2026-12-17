#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <compressapi.h>
#include <string.h>
#include "catalog.h"

typedef struct {
    char magic[8];
    uint32_t banks, slots, tracks, blocks, bytes, block_size, voices, programs;
} Header;

_Static_assert(sizeof(Header) == 40 && sizeof(Bank) == 40 && sizeof(Entry) == 8 &&
               sizeof(Program) == 24, "Invalid packing");

void catalog_close(Catalog *catalog)
{
    if (catalog->decoder)
        CloseDecompressor(catalog->decoder);
    if (catalog->view)
        UnmapViewOfFile(catalog->view);
    *catalog = (Catalog){0};
}

static bool parse(Catalog *catalog, size_t size)
{
    const Header *header = (const Header *)catalog->view;
    if (size < sizeof *header || memcmp(header->magic, "VSNAT03", 8) ||
        !header->banks || !header->blocks || header->blocks > 16384 || header->block_size != BLOCK_BYTES)
        return false;
    size_t total = sizeof *header + sizeof(Bank) * header->banks + sizeof(Entry) * header->slots
        + sizeof(Entry) * header->tracks + sizeof(Entry) * header->voices + sizeof(Program) * header->programs
        + sizeof(uint32_t) * (header->blocks + 1) + header->bytes;
    if (total != size)
        return false;
    catalog->bank_count = header->banks;
    catalog->slot_count = header->slots;
    catalog->track_count = header->tracks;
    catalog->block_count = header->blocks;
    catalog->voice_count = header->voices;
    catalog->program_count = header->programs;
    catalog->banks = (const Bank *)(header + 1);
    catalog->slots = (const Entry *)(catalog->banks + header->banks);
    catalog->tracks = catalog->slots + header->slots;
    catalog->voices = catalog->tracks + header->tracks;
    catalog->programs = (const Program *)(catalog->voices + header->voices);
    catalog->blocks = (const uint32_t *)(catalog->programs + header->programs);
    catalog->payload = (const uint8_t *)(catalog->blocks + header->blocks + 1);
    for (unsigned pos = 0; pos < header->banks; ++pos) {
        const Bank *bank = catalog->banks + pos;
        if (bank->base > header->slots || bank->key[0] > header->slots - bank->base)
            return false;
    }
    for (unsigned pos = 0; pos < header->blocks; ++pos)
        if (catalog->blocks[pos] >= catalog->blocks[pos + 1])
            return false;
    return catalog->blocks[0] == 0 && catalog->blocks[header->blocks] == header->bytes;
}

bool catalog_open(Catalog *catalog, const wchar_t *path)
{
    *catalog = (Catalog){0};
    HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, 0, NULL);
    if (file == INVALID_HANDLE_VALUE)
        return false;
    LARGE_INTEGER size = {0};
    HANDLE mapping = GetFileSizeEx(file, &size) && size.QuadPart > 0
        ? CreateFileMappingW(file, NULL, PAGE_READONLY, 0, 0, NULL) : NULL;
    CloseHandle(file);
    if (!mapping)
        return false;
    catalog->view = MapViewOfFile(mapping, FILE_MAP_READ, 0, 0, 0);
    CloseHandle(mapping);
    DECOMPRESSOR_HANDLE decoder = NULL;
    if (!catalog->view || !parse(catalog, (size_t)size.QuadPart) ||
        !CreateDecompressor(COMPRESS_ALGORITHM_MSZIP, NULL, &decoder)) {
        catalog_close(catalog);
        return false;
    }
    catalog->decoder = decoder;
    return true;
}

const Bank *catalog_bank(const Catalog *catalog, const uint32_t *header, const uint32_t *entries)
{
    if (!header || header[0] != 0x54414441 || header[1] != 0xff020001 || entries != header + 4)
        return NULL;
    uint32_t count = header[2];
    if (!count || count > 65535 || header[3] < 24 + count * 4)
        return NULL;
    uint32_t key[] = {count, header[3], entries[0], entries[count / 2], entries[count - 1],
                      entries[count], entries[count + 1]};
    size_t low = 0, high = catalog->bank_count;
    while (low < high) {
        size_t mid = (low + high) / 2;
        const Bank *bank = catalog->banks + mid;
        unsigned field = 0;
        while (field < 7 && key[field] == bank->key[field])
            ++field;
        if (field == 7)
            return bank;
        if (key[field] < bank->key[field])
            high = mid;
        else
            low = mid + 1;
    }
    return NULL;
}

static const Entry *lookup(const Entry *items, unsigned count, uint32_t hash, uint32_t mask)
{
    unsigned low = 0, high = count;
    while (low < high) {
        unsigned mid = (low + high) / 2;
        uint32_t key = items[mid].key & mask;
        if (hash == key) {
            if ((mid && (items[mid - 1].key & mask) == hash) ||
                (mid + 1 < count && (items[mid + 1].key & mask) == hash))
                return NULL;
            return items + mid;
        }
        if (hash < key)
            high = mid;
        else
            low = mid + 1;
    }
    return NULL;
}

uint32_t catalog_track(const Catalog *catalog, uint32_t hash)
{
    const Entry *entry = lookup(catalog->tracks, catalog->track_count, hash, UINT32_MAX);
    return entry ? entry->address : UINT32_MAX;
}

const Entry *catalog_speech(const Catalog *catalog, uint32_t voice, uint32_t stream)
{
    const Entry *entry = lookup(catalog->voices, catalog->voice_count, voice, UINT32_MAX);
    if (!entry || entry->address >= catalog->bank_count)
        return NULL;
    const Bank *bank = catalog->banks + entry->address;
    const Entry *slot = lookup(catalog->slots + bank->base, bank->key[0], stream, STREAM_MASK);
    return slot && slot->address != UINT32_MAX ? slot : NULL;
}

bool catalog_is_stem(const uint32_t *header)
{
    return header && header[0] == 0x54414441 && header[1] == 0xff250001 && header[2] == 2 &&
           (header[3] == 64 || header[3] == 72) && header[11] >> 24 == 0x48 && header[13] >> 24 == 0x55;
}

uint32_t catalog_stem(const Catalog *catalog, const uint32_t *header)
{
    if (!catalog_is_stem(header))
        return UINT32_MAX;
    uint32_t stream = header[9] & STREAM_MASK, signature = header[5] ^ header[7] ^ header[12] ^ header[13];
    unsigned low = 0, high = catalog->program_count;
    while (low < high) {
        unsigned mid = (low + high) / 2;
        if (catalog->programs[mid].stream < stream)
            low = mid + 1;
        else
            high = mid;
    }
    uint32_t address = UINT32_MAX;
    for (unsigned index = low; index < catalog->program_count; ++index) {
        const Program *program = catalog->programs + index;
        if (program->stream != stream)
            break;
        if (program->mode != SPEECH && program->signature == signature) {
            if (address != UINT32_MAX && address != program->address)
                return UINT32_MAX;
            address = program->address;
        }
    }
    return address;
}

const Program *catalog_resolve(const Catalog *catalog, uint32_t station, uint32_t duration, uint32_t source,
                               enum ProgramMatch *match)
{
    *match = NO_DURATION;
    if (!station || !duration)
        return NULL;
    const Program *result = NULL;
    bool ambiguous = false, known_station = false;
    unsigned durations = 0;
    for (unsigned index = 0; index < catalog->program_count; ++index) {
        const Program *item = catalog->programs + index;
        known_station |= item->station == station;
        uint32_t delta = item->duration > duration ? item->duration - duration : duration - item->duration;
        if (delta > 2)
            continue;
        ++durations;
        if (item->station && item->station != station) {
            if (*match == NO_DURATION)
                *match = OTHER_STATION;
            continue;
        }
        if (item->address == source && source != UINT32_MAX) {
            *match = PROGRAM_OK;
            return item;
        }
        if (item->mode == SPEECH || (!item->station && item->mode != PODCAST)) {
            *match = NEED_SOURCE;
            continue;
        }
        if (result)
            ambiguous = true;
        result = item;
    }
    if (result && result->mode == PODCAST && (known_station || durations != 1)) {
        *match = REJECT_PODCAST;
        return NULL;
    }
    if (result)
        *match = ambiguous ? MANY_PROGRAMS : PROGRAM_OK;
    return ambiguous ? NULL : result;
}

const Program *catalog_program(const Catalog *catalog, uint32_t station, uint32_t duration, uint32_t source)
{
    enum ProgramMatch match;
    return catalog_resolve(catalog, station, duration, source, &match);
}

bool catalog_read(Catalog *catalog, uint32_t address, Recording *recording)
{
    recording->count = 0;
    uint32_t block = address / BLOCK_BYTES, pos = address % BLOCK_BYTES;
    if (block >= catalog->block_count)
        return false;
    uint32_t start = catalog->blocks[block], length = catalog->blocks[block + 1] - start;
    SIZE_T written = 0;
    if (!Decompress(catalog->decoder, (void *)(catalog->payload + start), length,
                    recording->bytes, BLOCK_BYTES, &written) || pos + 4 > written)
        return false;
    uint16_t count;
    memcpy(&count, recording->bytes + pos + 2, 2);
    recording->kind = recording->bytes[pos];
    if (recording->kind >= CATEGORY_COUNT || !count || count > MAX_CUES)
        return false;
    pos += 4;
    recording->duration = 0;
    for (unsigned index = 0; index < count; ++index) {
        if (pos + 12 > written)
            return false;
        Cue *cue = &recording->cues[index];
        memcpy(&cue->start, recording->bytes + pos, 4);
        memcpy(&cue->end, recording->bytes + pos + 4, 4);
        memcpy(&cue->zh_size, recording->bytes + pos + 8, 2);
        memcpy(&cue->original_size, recording->bytes + pos + 10, 2);
        pos += 12;
        if (cue->start >= cue->end || cue->zh_size >= MAX_TEXT || cue->original_size >= MAX_TEXT ||
            pos + cue->zh_size + cue->original_size > written ||
            (index && cue->start < recording->cues[index - 1].start))
            return false;
        cue->zh = (const char *)recording->bytes + pos;
        cue->original = cue->zh + cue->zh_size;
        pos += cue->zh_size + cue->original_size;
        if (cue->end > recording->duration)
            recording->duration = cue->end;
    }
    recording->address = address;
    recording->count = count;
    return true;
}

int recording_index(const Recording *recording, uint32_t position)
{
    unsigned low = 0, high = recording->count;
    while (low < high) {
        unsigned mid = (low + high) / 2;
        if (position < recording->cues[mid].start)
            high = mid;
        else
            low = mid + 1;
    }
    return (int)low - 1;
}

const Cue *recording_cue(const Recording *recording, uint32_t position)
{
    int index = recording_index(recording, position);
    return index >= 0 && position < recording->cues[index].end ? &recording->cues[index] : NULL;
}
