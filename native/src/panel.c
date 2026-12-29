#define WIN32_LEAN_AND_MEAN
#include <math.h>
#include <stdio.h>
#include "panel.h"

static const COLORREF ink = RGB(246, 248, 251), muted = RGB(177, 184, 198);
static const COLORREF accent = RGB(255, 121, 161), dark = RGB(20, 21, 29);

static void fill(HDC context, Box box, COLORREF color, int radius)
{
    SetDCBrushColor(context, color);
    RoundRect(context, (int)box.left, (int)box.top, (int)(box.left + box.width),
              (int)(box.top + box.height), radius * 2, radius * 2);
}

static void text(HDC context, Box box, const wchar_t *value, COLORREF color)
{
    RECT rect = {(int)box.left, (int)box.top, (int)(box.left + box.width), (int)(box.top + box.height)};
    SetTextColor(context, color);
    DrawTextW(context, value, -1, &rect, DT_CENTER | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX);
}

void panel_render(HDC context, HFONT normal, HFONT strong, const EditorView *view, const Channel *style)
{
    static const wchar_t *tabs[] = {L"人物对白", L"警用调度", L"电台节目", L"双语歌词"};
    static const wchar_t *languages[] = {L"双语", L"简中", L"原文", L"繁中", L"繁+原"};
    int saved = SaveDC(context);
    SelectObject(context, GetStockObject(DC_BRUSH));
    SelectObject(context, GetStockObject(NULL_PEN));
    SelectObject(context, normal);
    fill(context, (Box){0, 0, PANEL_WIDTH, PANEL_HEIGHT}, RGB(78, 81, 96), 19);
    fill(context, (Box){1, 1, PANEL_WIDTH - 2, PANEL_HEIGHT - 2}, dark, 18);
    fill(context, (Box){18, 67, PANEL_WIDTH - 36, 2}, RGB(54, 55, 66), 1);
    fill(context, (Box){18, 138, PANEL_WIDTH - 36, 2}, RGB(54, 55, 66), 1);
    for (int index = 0; index < CONTROL_COUNT; ++index) {
        if (index >= COLOR_FIRST && index <= OPACITY)
            continue;
        bool active = index == TAB_DIALOGUE + view->group;
        COLORREF shade = index == SAVE ? accent : active ? RGB(92, 52, 76) :
            index == view->hover ? RGB(70, 73, 88) : RGB(39, 41, 52);
        if (index == SAVE && view->hover == SAVE)
            shade = RGB(255, 166, 194);
        fill(context, controls[index], shade, 9);
    }
    for (int row = 0; row < 3; ++row)
        for (int col = 0; col < 2; ++col)
            fill(context, (Box){24 + col * 8, 24 + row * 8, 4, 4}, muted, 2);
    SelectObject(context, strong);
    for (int group = 0; group < GROUP_COUNT; ++group)
        text(context, controls[TAB_DIALOGUE + group], tabs[group], view->group == group ? accent : ink);
    text(context, controls[SAVE], L"完成", dark);
    SelectObject(context, normal);
    text(context, controls[UNDO], L"撤销", view->undo ? ink : RGB(112, 114, 130));
    text(context, controls[REDO], L"重做", view->redo ? ink : RGB(112, 114, 130));
    text(context, controls[CENTER_PANEL], L"居中", muted);
    text(context, controls[TOGGLE], style->enabled ? L"显示" : L"隐藏", style->enabled ? ink : muted);
    text(context, controls[SMALLER], L"−", ink);
    text(context, controls[LARGER], L"+", ink);
    wchar_t buffer[96];
    swprintf(buffer, 96, L"%d", style->size);
    text(context, (Box){116, 81, 38, 44}, buffer, ink);
    text(context, controls[LANGUAGE], languages[style->language], ink);
    for (int index = COLOR_FIRST; index <= COLOR_LAST; ++index) {
        uint32_t rgb = palette[index - COLOR_FIRST];
        float left = controls[index].left + 5;
        if (style->color == rgb || index == view->hover) {
            fill(context, (Box){left - 4, 87, 32, 32}, style->color == rgb ? ink : muted, 16);
            fill(context, (Box){left - 2, 89, 28, 28}, dark, 14);
        }
        fill(context, (Box){left, 91, 24, 24}, RGB(rgb >> 16, rgb >> 8, rgb), 12);
    }
    text(context, (Box){470, 81, 72, 44}, L"可见度", muted);
    Box slider = controls[OPACITY];
    float progress = slider.width * style->opacity / 100;
    fill(context, (Box){slider.left, 100, slider.width, 6}, RGB(69, 74, 88), 3);
    if (progress > 0)
        fill(context, (Box){slider.left, 100, progress, 6}, accent, 3);
    fill(context, (Box){slider.left + progress - 8, 95, 16, 16}, ink, 8);
    swprintf(buffer, 96, L"%d%%", style->opacity);
    text(context, (Box){645, 81, 64, 44}, buffer, ink);
    swprintf(buffer, 96, L"X  %d%%    Y  %d%%", style->horizontal, style->vertical);
    text(context, (Box){6, 155, 194, 42}, view->failed ? L"保存失败" : buffer, view->failed ? accent : muted);
    text(context, controls[RESET], L"重置本频道", ink);
    text(context, controls[CANCEL], L"取消", ink);
    RestoreDC(context, saved);
}

void panel_trace(HDC context, HFONT normal, HFONT strong, const TraceView *view)
{
    static const wchar_t *const labels[] = {L"", L"声源", L"匹配", L"节目流", L"警情", L"无线电", L"最近音频", L""};
    int saved = SaveDC(context);
    SelectObject(context, GetStockObject(DC_BRUSH));
    SelectObject(context, GetStockObject(NULL_PEN));
    fill(context, (Box){0, 0, TRACE_WIDTH, TRACE_HEIGHT}, dark, 14);
    fill(context, (Box){16, 40, TRACE_WIDTH - 32, 1}, RGB(68, 72, 85), 0);
    fill(context, (Box){16, 218, TRACE_WIDTH - 32, 1}, RGB(68, 72, 85), 0);
    COLORREF highlight = view->warning ? accent : RGB(125, 234, 207);
    fill(context, (Box){18, 16, 10, 10}, highlight, 5);
    for (unsigned row = 0; row < TRACE_ROWS; ++row) {
        int top = row == 0 ? 6 : row == 7 ? 222 : 43 + ((int)row - 1) * 29;
        RECT box = {row == 0 ? 40 : 18, top, TRACE_WIDTH - 14, top + 29};
        UINT flags = DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX | DT_END_ELLIPSIS;
        SelectObject(context, row ? normal : strong);
        if (*labels[row]) {
            SetTextColor(context, row == 4 || row == 5 ? RGB(252, 201, 139) : RGB(144, 208, 255));
            DrawTextW(context, labels[row], -1, &box, flags);
            box.left = 112;
        }
        SetTextColor(context, !row ? highlight : row == 7 ? muted : ink);
        DrawTextW(context, view->rows[row], -1, &box, flags);
    }
    RestoreDC(context, saved);
}

void panel_selection(const vise_draw_api_v1 *draw, const Geometry *geometry, const EditorView *view)
{
    float size = fmaxf(1, geometry->height / 1080);
    Box box = geometry->groups[view->group];
    if (!draw->draw_rect_outline || !draw->draw_rect || box.width <= 0)
        return;
    draw->draw_rect_outline(draw->ctx, box.left, box.top, box.width, box.height, 1, 0.41f, 0.61f, 1, 5 * size, 2 * size);
    for (int corner = 0; corner < 4; ++corner) {
        float left = box.left + ((corner & 1) ? box.width : 0);
        float top = box.top + ((corner & 2) ? box.height : 0);
        draw->draw_rect(draw->ctx, left - 6 * size, top - 6 * size, 12 * size, 12 * size, 1, 0.41f, 0.61f, 1, 5 * size);
        draw->draw_rect(draw->ctx, left - 4 * size, top - 4 * size, 8 * size, 8 * size, 1, 1, 1, 1, 4 * size);
    }
}

void panel_cursor(const vise_draw_api_v1 *draw, const EditorView *view)
{
    if (!view->cursor || !draw->draw_line)
        return;
    float horizontal = view->mouse_x, vertical = view->mouse_y;
    for (int pass = 0; pass < 2; ++pass) {
        float ink_value = pass ? 1 : 0;
        float width = pass ? 2 : 4;
        draw->draw_line(draw->ctx, horizontal - 8, vertical, horizontal + 8, vertical,
                        ink_value, ink_value, ink_value, 1, width);
        draw->draw_line(draw->ctx, horizontal, vertical - 8, horizontal, vertical + 8,
                        ink_value, ink_value, ink_value, 1, width);
    }
}
