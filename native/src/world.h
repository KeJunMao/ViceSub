#pragma once
#include <vise.h>
#include "playback.h"

typedef void (*Report)(const char *, ...);

typedef struct {
    uint64_t low, high;
    uint32_t station;
    bool on;
} VehicleRadio;

bool world_radio(const vise_host_api_v1 *api, VehicleRadio *radio);
bool world_incident(const vise_host_api_v1 *api);
void world_sample(const vise_host_api_v1 *api, Playback *player, Catalog *catalog, unsigned radius, Report report);
void world_reset(void);
