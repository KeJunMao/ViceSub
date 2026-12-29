#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <math.h>
#include <stdio.h>
#include <string.h>
#include "editor.h"

const uint32_t palette[] = {0xffffff, 0xffd580, 0xff91bc, 0xd9b1ff, 0x9bbeff, 0x73f2d0};
const Layout defaults = {.channels = {
    {50, 95, 27, 100, BILINGUAL, 1, 0xffffff},
    {6, 15, 27, 100, BILINGUAL, 1, 0xffffff},
    {52, 4, 28, 100, BILINGUAL, 1, 0xffffff},
    {87, 49, 27, 100, BILINGUAL, 1, 0xffffff}
}};
static const wchar_t *sections[] = {L"Dialogue", L"Dispatch", L"Radio", L"Lyrics"};

const Box controls[] = {
    [GRIP] = {12, 12, 36, 44},
    [TAB_DIALOGUE] = {54, 12, 104, 44}, [TAB_DISPATCH] = {162, 12, 104, 44},
    [TAB_RADIO] = {270, 12, 104, 44}, [TAB_LYRICS] = {378, 12, 104, 44},
    [UNDO] = {494, 12, 64, 44}, [REDO] = {562, 12, 64, 44}, [CENTER_PANEL] = {630, 12, 68, 44},
    [TOGGLE] = {14, 81, 62, 44}, [SMALLER] = {84, 81, 32, 44}, [LARGER] = {154, 81, 32, 44},
    [LANGUAGE] = {194, 81, 66, 44},
    {268, 81, 34, 44}, {302, 81, 34, 44}, {336, 81, 34, 44},
    {370, 81, 34, 44}, {404, 81, 34, 44}, {438, 81, 34, 44},
    [OPACITY] = {548, 81, 90, 44},
    [RESET] = {342, 155, 128, 42},
    [CANCEL] = {500, 155, 92, 42}, [SAVE] = {600, 155, 98, 42}
};

static int clamp(int value, int low, int high)
{
    return value < low ? low : value > high ? high : value;
}

static int read_int(const wchar_t *path, const wchar_t *section, const wchar_t *key,
                    int fallback, int low, int high)
{
    int value = (int)GetPrivateProfileIntW(section, key, fallback, path);
    return value < low || value > high ? fallback : value;
}

void layout_read(Layout *layout, const wchar_t *path)
{
    *layout = defaults;
    for (int group = 0; group < GROUP_COUNT; ++group) {
        const wchar_t *section = sections[group];
        Channel *item = layout->channels + group;
        item->horizontal = read_int(path, section, L"X", item->horizontal, 0, 100);
        item->vertical = read_int(path, section, L"Y", item->vertical, 0, 100);
        item->size = read_int(path, section, L"Size", item->size, 14, 48);
        item->opacity = read_int(path, section, L"Opacity", item->opacity, 0, 100);
        item->language = read_int(path, section, L"Language", item->language, BILINGUAL, LANGUAGE_COUNT - 1);
        item->enabled = read_int(path, section, L"Enabled", item->enabled, 0, 1);
        wchar_t hex[16];
        if (GetPrivateProfileStringW(section, L"Color", L"", hex, 16, path) == 6 &&
            wcsspn(hex, L"0123456789abcdefABCDEF") == 6)
            item->color = (uint32_t)wcstoul(hex, NULL, 16);
    }
}

bool layout_save(const Layout *layout, const wchar_t *path)
{
    wchar_t stage[1100];
    if (swprintf(stage, 1100, L"%ls.%lu.tmp", path, GetCurrentProcessId()) < 0)
        return false;
    if (!CopyFileW(path, stage, FALSE) && GetLastError() != ERROR_FILE_NOT_FOUND)
        return false;
    for (int group = 0; group < GROUP_COUNT; ++group) {
        const Channel *item = layout->channels + group;
        wchar_t fields[256];
        int length = swprintf(fields, 256,
            L"X=%d|Y=%d|Size=%d|Opacity=%d|Language=%d|Enabled=%d|Color=%06X|",
            item->horizontal, item->vertical, item->size, item->opacity, item->language,
            item->enabled, item->color);
        for (int index = 0; index < length; ++index)
            if (fields[index] == L'|')
                fields[index] = 0;
        if (length <= 0 || !WritePrivateProfileSectionW(sections[group], fields, stage)) {
            DeleteFileW(stage);
            return false;
        }
    }
    if (MoveFileExW(stage, path, MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH))
        return true;
    DeleteFileW(stage);
    return false;
}

Box editor_panel(const EditorView *view, const Geometry *geometry)
{
    float scale = fminf(geometry->width / 1500, fmaxf(0.82f, geometry->height / 1080));
    float width = PANEL_WIDTH * scale, height = PANEL_HEIGHT * scale;
    float left = geometry->width * view->panel_x - width / 2;
    float top = geometry->height * view->panel_y - height / 2;
    return (Box){fmaxf(0, fminf(left, geometry->width - width)),
                 fmaxf(0, fminf(top, geometry->height - height)), width, height};
}

void editor_begin(Editor *editor, const Layout *layout, const Frame *frame)
{
    static const Caption placeholders[LANE_COUNT] = {
        [PRIMARY] = {.kind = NPC, .speaker = 'A', .alpha = 1,
            .zh = "咱们从海边那条路走吧。", .original = "Let's take the road by the beach."},
        [DISPATCH] = {.kind = CENTRAL, .alpha = 1,
            .zh = "各单位注意，空中支援在路上。", .original = "All units, air support is on the way."},
        [PROGRAM] = {.kind = RADIO, .alpha = 1,
            .zh = "你正在收听午夜电台。", .original = "You're tuned in to Midnight Radio."},
        [PREVIOUS] = {.kind = MUSIC, .alpha = 1, .zh = "晚风吹过长街", .original = "An evening breeze along the avenue"},
        [ACTIVE] = {.kind = MUSIC, .alpha = 1, .zh = "让霓虹带我回家", .original = "Let the neon lead me home"},
        [UPCOMING] = {.kind = MUSIC, .alpha = 1, .zh = "沿海岸一路向南", .original = "Follow the coast down south"}
    };
    memset(editor, 0, sizeof *editor);
    editor->view = (EditorView){.open = true, .panel_x = 0.445f, .panel_y = 0.5f, .hover = -1};
    editor->draft = editor->history[0] = *layout;
    editor->frozen = *frame;
    const int lanes[] = {PRIMARY, DISPATCH, PROGRAM, ACTIVE};
    if (!editor->frozen.lines[PRIMARY].alpha && editor->frozen.lines[SECONDARY].alpha)
        editor->frozen.lines[PRIMARY] = editor->frozen.lines[SECONDARY];
    editor->frozen.lines[SECONDARY] = (Caption){0};
    for (int lane = DISPATCH + 1; lane < PROGRAM; ++lane) {
        if (!editor->frozen.lines[DISPATCH].alpha && editor->frozen.lines[lane].alpha)
            editor->frozen.lines[DISPATCH] = editor->frozen.lines[lane];
        editor->frozen.lines[lane] = (Caption){0};
    }
    editor->frozen.shift = 0;
    for (int group = 0; group < GROUP_COUNT; ++group) {
        int lane = lanes[group];
        if (!editor->frozen.lines[lane].alpha) {
            if (group == SONG) {
                for (int row = PREVIOUS; row <= UPCOMING; ++row)
                    editor->frozen.lines[row] = placeholders[row];
            } else {
                editor->frozen.lines[lane] = placeholders[lane];
            }
        }
        editor->frozen.lines[lane].alpha = 1;
    }
}

static void checkpoint(Editor *editor)
{
    if (memcmp(&editor->history[editor->index], &editor->draft, sizeof editor->draft)) {
        if (editor->index == HISTORY_LIMIT - 1) {
            memmove(editor->history, editor->history + 1, sizeof(Layout) * (HISTORY_LIMIT - 1));
            --editor->index;
        }
        editor->history[++editor->index] = editor->draft;
        editor->last = editor->index;
    }
    editor->view.undo = editor->index > 0;
    editor->view.redo = editor->index < editor->last;
    editor->view.failed = false;
}

static int choose(Editor *editor, int button)
{
    EditorView *view = &editor->view;
    Channel *style = &editor->draft.channels[view->group];
    if (button >= TAB_DIALOGUE && button <= TAB_LYRICS)
        view->group = button - TAB_DIALOGUE;
    else if (button >= COLOR_FIRST && button <= COLOR_LAST)
        style->color = palette[button - COLOR_FIRST];
    switch (button) {
    case UNDO:
        if (editor->index > 0)
            editor->draft = editor->history[--editor->index];
        break;
    case REDO:
        if (editor->index < editor->last)
            editor->draft = editor->history[++editor->index];
        break;
    case CENTER_PANEL: view->panel_x = view->panel_y = 0.5f; break;
    case TOGGLE: style->enabled = !style->enabled; break;
    case SMALLER: style->size = clamp(style->size - 1, 14, 48); break;
    case LARGER: style->size = clamp(style->size + 1, 14, 48); break;
    case LANGUAGE: style->language = (style->language + 1) % LANGUAGE_COUNT; break;
    case RESET: *style = defaults.channels[view->group]; break;
    case CANCEL: return DISCARD_EDIT;
    case SAVE: return COMMIT_EDIT;
    }
    checkpoint(editor);
    return KEEP_EDITING;
}

int editor_key(Editor *editor, unsigned code, bool control)
{
    EditorView *view = &editor->view;
    if (code == VK_ESCAPE && editor->drag) {
        if (editor->drag == MOVE_PANEL) {
            view->panel_x = editor->panel_x;
            view->panel_y = editor->panel_y;
        }
        editor->draft = editor->history[editor->index];
        editor->drag = IDLE;
        return KEEP_EDITING;
    }
    if (code == VK_RETURN)
        return COMMIT_EDIT;
    if (editor->drag)
        return KEEP_EDITING;
    if (code == VK_ESCAPE)
        return DISCARD_EDIT;
    if (control && (code == 'Z' || code == 'Y'))
        return choose(editor, code == 'Z' ? UNDO : REDO);
    if (code >= '1' && code <= '4')
        return choose(editor, TAB_DIALOGUE + (int)code - '1');
    if (code == VK_OEM_PLUS || code == VK_OEM_MINUS)
        return choose(editor, code == VK_OEM_PLUS ? LARGER : SMALLER);
    Channel *style = &editor->draft.channels[view->group];
    style->horizontal = clamp(style->horizontal + (code == VK_RIGHT) - (code == VK_LEFT), 0, 100);
    style->vertical = clamp(style->vertical + (code == VK_DOWN) - (code == VK_UP), 0, 100);
    checkpoint(editor);
    return KEEP_EDITING;
}

static bool contains(Box box, float horizontal, float vertical)
{
    return horizontal >= box.left && vertical >= box.top &&
        horizontal < box.left + box.width && vertical < box.top + box.height;
}

static void begin_drag(Editor *editor, const Geometry *geometry)
{
    EditorView *view = &editor->view;
    for (int order = -1; order < GROUP_COUNT; ++order) {
        int group = order < 0 ? view->group : order;
        Box area = geometry->groups[group];
        if (area.width <= 0)
            continue;
        float horizontal = view->mouse_x - area.left, vertical = view->mouse_y - area.top;
        float radius = fmaxf(10, geometry->height / 90);
        if (horizontal < -radius || horizontal > area.width + radius ||
            vertical < -radius || vertical > area.height + radius)
            continue;
        bool corner = (horizontal < radius || horizontal > area.width - radius) &&
            (vertical < radius || vertical > area.height - radius);
        editor->corner_x = horizontal < area.width / 2 ? -1 : 1;
        editor->corner_y = vertical < area.height / 2 ? -1 : 1;
        editor->initial = area;
        editor->drag = corner && group == view->group ? RESIZE_TEXT : MOVE_TEXT;
        view->group = group;
        return;
    }
}

int editor_pointer(Editor *editor, const Geometry *geometry, float horizontal, float vertical, bool pressed)
{
    if (geometry->width < 1 || geometry->height < 1)
        return KEEP_EDITING;
    EditorView *view = &editor->view;
    view->mouse_x = horizontal;
    view->mouse_y = vertical;
    bool clicked = pressed && !editor->pressed;
    editor->pressed = pressed;
    Box panel = editor_panel(view, geometry);
    float scale = panel.width / PANEL_WIDTH;
    float local_x = (horizontal - panel.left) / scale, local_y = (vertical - panel.top) / scale;
    view->hover = -1;
    for (int index = 0; index < CONTROL_COUNT; ++index)
        if (contains(controls[index], local_x, local_y))
            view->hover = index;
    if (clicked) {
        editor->start_x = horizontal;
        editor->start_y = vertical;
        if (view->hover == GRIP) {
            editor->drag = MOVE_PANEL;
            editor->panel_x = view->panel_x;
            editor->panel_y = view->panel_y;
        } else if (view->hover == OPACITY) {
            editor->drag = SLIDE;
        } else if (view->hover >= 0) {
            return choose(editor, view->hover);
        } else if (!contains(panel, horizontal, vertical)) {
            begin_drag(editor, geometry);
        }
    }
    if (!editor->drag)
        return KEEP_EDITING;
    float delta_x = horizontal - editor->start_x, delta_y = vertical - editor->start_y;
    Channel *style = &editor->draft.channels[view->group];
    Channel start = editor->history[editor->index].channels[view->group];
    if (editor->drag == MOVE_TEXT) {
        style->horizontal = clamp(start.horizontal + (int)roundf(delta_x * 100 / geometry->width), 0, 100);
        style->vertical = clamp(start.vertical + (int)roundf(delta_y * 100 / geometry->height), 0, 100);
    } else if (editor->drag == RESIZE_TEXT) {
        float width = editor->initial.width, height = editor->initial.height;
        float projection = (delta_x * editor->corner_x * width + delta_y * editor->corner_y * height);
        style->size = clamp((int)roundf(start.size * (1 + 2 * projection / (width * width + height * height))), 14, 48);
    } else if (editor->drag == MOVE_PANEL) {
        view->panel_x = fmaxf(0, fminf(1, editor->panel_x + delta_x / geometry->width));
        view->panel_y = fmaxf(0, fminf(1, editor->panel_y + delta_y / geometry->height));
    } else if (editor->drag == SLIDE) {
        style->opacity = clamp((int)roundf((local_x - controls[OPACITY].left) * 100 / controls[OPACITY].width), 0, 100);
    }
    if (!pressed) {
        checkpoint(editor);
        editor->drag = IDLE;
    }
    return KEEP_EDITING;
}
