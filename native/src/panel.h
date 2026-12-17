#pragma once
#include <windows.h>
#include "hud.h"

void panel_render(HDC context, HFONT normal, HFONT strong, const EditorView *view, const Channel *style);
enum { TRACE_WIDTH = 624, TRACE_HEIGHT = 256 };
void panel_trace(HDC context, HFONT normal, HFONT strong, const TraceView *view);
void panel_selection(const vise_draw_api_v1 *draw, const Geometry *geometry, const EditorView *view);
void panel_cursor(const vise_draw_api_v1 *draw, const EditorView *view);
