#pragma once
#include <vise.h>
#include "editor.h"
#include "trace.h"

enum { CANVAS_WIDTH = 1024, CANVAS_HEIGHT = 256 };

typedef struct {
    float backdrop;
} Style;

typedef struct {
    Layout layout;
    EditorView edit;
    Frame frame;
    TraceView trace;
    uint64_t time_ms;
    bool show_speakers, animate_dispatch;
} Scene;

bool hud_init(Style style);
void hud_close(void);
void hud_publish(const Scene *scene);
Geometry hud_geometry(void);
PaintTrace hud_paint_trace(void);
void VISE_CALL hud_draw(void *user, const vise_draw_api_v1 *draw);
const uint8_t *hud_rasterize(const Caption *caption, bool speakers);
