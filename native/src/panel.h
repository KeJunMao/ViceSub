#pragma once
#include <windows.h>
#include "hud.h"

void panel_render(HDC context, HFONT normal, HFONT strong, const EditorView *view, const Channel *style);
void panel_selection(const vise_draw_api_v1 *draw, const Geometry *geometry, const EditorView *view);
void panel_cursor(const vise_draw_api_v1 *draw, const EditorView *view);
