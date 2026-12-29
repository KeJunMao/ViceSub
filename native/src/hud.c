#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <math.h>
#include <stdio.h>
#include <string.h>
#include "panel.h"

typedef struct {
    uint32_t size;
    void *ctx;
    void (*widget_functions[20])(void);
    uint32_t (VISE_CALL *create)(void *, uint32_t, uint32_t);
    int (VISE_CALL *update)(void *, uint32_t, const uint8_t *, size_t, uint32_t);
    int (VISE_CALL *draw)(void *, uint32_t, float, float, float, float, float, float, float, float);
    void (VISE_CALL *destroy)(void *, uint32_t);
} CanvasBridge;

typedef int (VISE_CALL *GetBridge)(void *, uint32_t);
_Static_assert(offsetof(CanvasBridge, create) == 176 && sizeof(CanvasBridge) == 208,
               "Unexpected VISE x64 canvas bridge layout");

static CanvasBridge bridge;
typedef struct {
    uint32_t canvas;
    uint32_t color;
    bool speakers;
    Caption rendered;
    int width, height;
} Layer;

static Layer layers[LANE_COUNT];
typedef struct {
    uint64_t id, entered, last_seen, moved;
    float alpha, offset, origin, target;
} DispatchRow;

static DispatchRow rows[DISPATCH_ROWS];
static bool was_animated;
static SRWLOCK lifecycle = SRWLOCK_INIT;
static bool hud_ready;
static SRWLOCK guard = SRWLOCK_INIT;
static Scene current;
static Geometry viewport;
static uint32_t toolbox;
static uint32_t monitor;
static TraceView last_trace;
static PaintTrace receipt;
static unsigned painted;
static EditorView last_view;
static Channel last_channel;
static Style style;
static HDC context;
static HBITMAP bitmap;
static HGDIOBJ old_bitmap, old_font;
static HFONT fonts[9];
static uint32_t *mask;
static uint8_t rgba[CANVAS_HEIGHT * CANVAS_WIDTH * 4];
static int mask_top, mask_bottom = CANVAS_HEIGHT;
static int rgba_top, rgba_bottom = CANVAS_HEIGHT;
static int content_width, content_height;
static int wrap_width;
static uint32_t foreground = 0xffffff;

static bool create_surface(void)
{
    if (context)
        return true;
    BITMAPINFO info = {.bmiHeader = {.biSize = sizeof(BITMAPINFOHEADER), .biWidth = CANVAS_WIDTH,
        .biHeight = -CANVAS_HEIGHT, .biPlanes = 1, .biBitCount = 32, .biCompression = BI_RGB}};
    context = CreateCompatibleDC(NULL);
    if (!context)
        return false;
    bitmap = CreateDIBSection(context, &info, DIB_RGB_COLORS, (void **)&mask, NULL, 0);
    if (!bitmap) {
        DeleteDC(context);
        context = NULL;
        return false;
    }
    old_bitmap = SelectObject(context, bitmap);
    old_font = GetCurrentObject(context, OBJ_FONT);
    SetBkMode(context, TRANSPARENT);
    SetTextColor(context, RGB(255, 255, 255));
    const int sizes[] = {32, 23, 21, 27, 19, 21, 22, 16, 19};
    for (unsigned index = 0; index < 9; ++index)
        fonts[index] = CreateFontW(-sizes[index], 0, 0, 0, index % 3 == 1 ? FW_MEDIUM : FW_BOLD,
            FALSE, FALSE, FALSE, DEFAULT_CHARSET, OUT_TT_PRECIS, CLIP_DEFAULT_PRECIS,
            ANTIALIASED_QUALITY, DEFAULT_PITCH, L"Microsoft YaHei UI");
    return true;
}

static bool bilingual(unsigned language)
{
    return language == BILINGUAL || language == TRADITIONAL_BILINGUAL;
}

static void decode_line(const char *text, wchar_t *line, bool traditional)
{
    enum { CAPACITY = MAX_TEXT + 64 };
    if (!MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, text, -1, line, CAPACITY)) {
        line[0] = 0;
        return;
    }
    if (traditional) {
        wchar_t converted[CAPACITY];
        int length = LCMapStringEx(L"zh-CN", LCMAP_TRADITIONAL_CHINESE, line, -1,
                                   converted, CAPACITY, NULL, NULL, 0);
        if (length > 0)
            memcpy(line, converted, (size_t)length * sizeof *line);
    }
}

static int draw_line(wchar_t *line, unsigned font, int bottom, int *width, bool measure)
{
    if (!line[0])
        return bottom;
    SelectObject(context, fonts[font]);
    UINT flags = (wrap_width == CANVAS_WIDTH ? DT_CENTER : DT_LEFT) | DT_WORDBREAK | DT_NOPREFIX | DT_EDITCONTROL;
    RECT box = {18, 0, wrap_width - 18, 0};
    DrawTextW(context, line, -1, &box, flags | DT_CALCRECT);
    int measured = box.right - box.left;
    if (measured > *width)
        *width = min(measured, wrap_width - 36);
    int top = bottom - box.bottom;
    if (measure)
        return top;
    if (top < 5)
        top = 5;
    box = (RECT){18, top, wrap_width - 18, bottom};
    DrawTextW(context, line, -1, &box, flags | DT_END_ELLIPSIS);
    return top;
}

static void composite(int top, int bottom, SIZE prefix, int secondary_start, enum Category kind)
{
    const uint8_t cool[] = {144, 208, 255}, warm[] = {254, 208, 135}, mint[] = {115, 242, 208};
    const uint8_t main[] = {(uint8_t)(foreground >> 16), (uint8_t)(foreground >> 8), (uint8_t)foreground};
    const uint8_t muted[] = {main[0] * 9 / 10, main[1] * 9 / 10, main[2] * 9 / 10};
    const uint8_t *label = kind == HELI || kind == AVIATION ? mint :
        kind == OFFICER || kind == OFFICER_RADIO ? warm : kind == NPC ? muted : cool;
    GdiFlush();
    if (rgba_bottom > rgba_top)
        memset(rgba + rgba_top * CANVAS_WIDTH * 4, 0, (size_t)(rgba_bottom - rgba_top) * CANVAS_WIDTH * 4);
    int row_start = max(4, top - 6);
    int row_end = min(CANVAS_HEIGHT - 2, bottom + 6);
    int col_start = 4, col_end = CANVAS_WIDTH - 4;
    if (content_width <= 0 || row_start >= row_end) {
        rgba_top = rgba_bottom = 0;
        return;
    }
    if (wrap_width == CANVAS_WIDTH) {
        int half = content_width / 2 + 24;
        col_start = max(4, CANVAS_WIDTH / 2 - half);
        col_end = min(CANVAS_WIDTH - 4, CANVAS_WIDTH / 2 + half);
    } else {
        col_end = min(CANVAS_WIDTH - 4, min(wrap_width, 18 + content_width + 24));
    }
    int label_end = min(top + prefix.cy, secondary_start);
    int label_left = CANVAS_WIDTH;
    for (int row = row_start; row < row_end; ++row) {
        int base = row * CANVAS_WIDTH;
        for (int col = col_start; col < col_end; ++col) {
            int pos = base + col;
            unsigned coverage = mask[pos] & 255;
            if (!coverage)
                continue;
            if (row >= top && row < label_end && col < label_left)
                label_left = col;
            for (int dy = -2; dy <= 3; ++dy) {
                for (int dx = -2; dx <= 2; ++dx) {
                    if (dx * dx + dy * dy > 10)
                        continue;
                    int target = pos + dy * CANVAS_WIDTH + dx;
                    if (target >= CANVAS_WIDTH * CANVAS_HEIGHT)
                        continue;
                    uint8_t *alpha = &rgba[target * 4 + 3];
                    unsigned shadow = coverage * (dy == 3 ? 60 : dx * dx + dy * dy > 3 ? 70 : 211) / 255;
                    if (*alpha < shadow)
                        *alpha = (uint8_t)shadow;
                }
            }
        }
    }
    for (int row = row_start; row < row_end; ++row) {
        int base = row * CANVAS_WIDTH;
        for (int col = col_start; col < col_end; ++col) {
            int pos = base + col;
            unsigned coverage = mask[pos] & 255;
            if (!coverage)
                continue;
            const uint8_t *tint = row >= top && row < label_end && col < label_left + prefix.cx - 2 ?
                label : row >= secondary_start ? muted : main;
            uint8_t *pixel = rgba + 4 * pos;
            unsigned alpha = coverage + (255 - coverage) * pixel[3] / 255;
            for (unsigned channel = 0; channel < 3; ++channel)
                pixel[channel] = (uint8_t)(tint[channel] * coverage / alpha);
            pixel[3] = (uint8_t)alpha;
        }
    }
    rgba_top = max(0, row_start - 2);
    rgba_bottom = min(CANVAS_HEIGHT, row_end + 3);
}

const uint8_t *hud_rasterize(const Caption *caption, bool speakers)
{
    static const char *labels[] = {"路人", "警员", "调度中心", "空中调度", "航空无线电", "警员"};
    static const char *english[] = {"Pedestrian", "Officer", "Dispatch", "Air Support", "Aviation", "Officer"};
    if (!create_surface())
        return NULL;
    wrap_width = caption->kind == MUSIC ? 512 :
        caption->kind >= CENTRAL && caption->kind <= OFFICER_RADIO ? 660 : CANVAS_WIDTH;
    if (mask_bottom > mask_top)
        memset(mask + mask_top * CANVAS_WIDTH, 0, (size_t)(mask_bottom - mask_top) * CANVAS_WIDTH * sizeof *mask);
    const char *main = caption->language == ORIGINAL || !caption->zh[0] ? caption->original : caption->zh;
    if (!main[0])
        main = caption->zh;
    bool traditional = caption->language == TRADITIONAL || caption->language == TRADITIONAL_BILINGUAL;
    char label[64] = {0};
    if (speakers && (unsigned)caption->kind <= OFFICER_RADIO) {
        bool original = caption->language == ORIGINAL;
        static const char *hant[] = {"路人", "警員", "調度中心", "空中調度", "航空無線電", "警員"};
        const char *name = (original ? english : traditional ? hant : labels)[caption->kind];
        char suffix[8] = {0};
        if ((caption->kind <= OFFICER || caption->kind == OFFICER_RADIO) && caption->speaker)
            snprintf(suffix, sizeof suffix, caption->partner ? "%c/%c" : "%c", caption->speaker, caption->partner);
        snprintf(label, sizeof label, "%s%s%s", name, suffix, original ? ": " : "：");
    }
    char combined[MAX_TEXT + 64];
    if (*label) {
        snprintf(combined, sizeof combined, "%s%s", label, main);
        main = combined;
    }
    bool both = bilingual(caption->language) && caption->zh[0] && caption->original[0]
        && strcmp(caption->zh, caption->original);
    wchar_t primary[MAX_TEXT + 64], secondary_line[MAX_TEXT + 64];
    decode_line(main, primary, traditional && caption->zh[0]);
    if (both)
        decode_line(caption->original, secondary_line, false);
    int bottom = CANVAS_HEIGHT - 8;
    unsigned font = 0;
    while (font < 6) {
        int width = 0;
        int space = both ? draw_line(secondary_line, font + 1, bottom, &width, true) - 2 : bottom;
        if (draw_line(primary, font, space, &width, true) >= 8)
            break;
        font += 3;
    }
    content_width = 0;
    if (both) {
        int width = 0;
        if (draw_line(secondary_line, font + 1, bottom, &width, true) < 70)
            both = false;
    }
    int secondary = both ? draw_line(secondary_line, font + 1, bottom, &content_width, false) : CANVAS_HEIGHT;
    int top = draw_line(primary, font, both ? secondary - 2 : bottom, &content_width, false);
    SIZE prefix = {0};
    if (*label) {
        wchar_t name[64];
        int length = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, label, -1, name, 64);
        if (length > 1)
            GetTextExtentPoint32W(context, name, length - 1, &prefix);
    }
    content_height = bottom - top;
    mask_top = max(0, top - 8);
    mask_bottom = min(CANVAS_HEIGHT, bottom + 8);
    composite(top, bottom, prefix, secondary, caption->kind);
    return rgba;
}

bool hud_init(Style options)
{
    AcquireSRWLockExclusive(&lifecycle);
    style = options;
    bridge = (CanvasBridge){0};
    memset(rows, 0, sizeof rows);
    was_animated = false;
    last_view = (EditorView){0};
    last_channel = (Channel){0};
    mask_top = rgba_top = 0;
    mask_bottom = rgba_bottom = CANVAS_HEIGHT;
    AcquireSRWLockExclusive(&guard);
    current = (Scene){0};
    viewport = (Geometry){0};
    ReleaseSRWLockExclusive(&guard);
    HMODULE core = GetModuleHandleW(L"vise_core.dll");
    bool ok = false;
    if (core) {
        GetBridge get = (GetBridge)(void *)GetProcAddress(core, "vise_core_get_ui_bridge");
        CanvasBridge candidate = {0};
        ok = get && get(&candidate, sizeof candidate) && candidate.size >= sizeof candidate &&
            candidate.create && candidate.update && candidate.draw && candidate.destroy;
        if (ok)
            bridge = candidate;
    }
    hud_ready = ok;
    ReleaseSRWLockExclusive(&lifecycle);
    return ok;
}

void hud_publish(const Scene *scene)
{
    AcquireSRWLockExclusive(&guard);
    current = *scene;
    ReleaseSRWLockExclusive(&guard);
}

Geometry hud_geometry(void)
{
    AcquireSRWLockShared(&guard);
    Geometry result = viewport;
    ReleaseSRWLockShared(&guard);
    return result;
}

PaintTrace hud_paint_trace(void)
{
    AcquireSRWLockShared(&guard);
    PaintTrace result = receipt;
    ReleaseSRWLockShared(&guard);
    return result;
}

static bool prepare(Layer *layer, Caption *caption, const Channel *channel, bool speakers)
{
    if (caption->alpha <= 0)
        return false;
    caption->language = channel->language;
    if (!layer->canvas)
        layer->canvas = bridge.create(bridge.ctx, CANVAS_WIDTH, CANVAS_HEIGHT);
    if (!layer->canvas)
        return false;
    Caption *last = &layer->rendered;
    if (layer->speakers != speakers || layer->color != channel->color ||
        caption->kind != last->kind || caption->language != last->language ||
        (speakers && (caption->speaker != last->speaker || caption->partner != last->partner)) ||
        strcmp(caption->zh, last->zh) || strcmp(caption->original, last->original)) {
        foreground = channel->color;
        const uint8_t *pixels = hud_rasterize(caption, speakers);
        if (!pixels || !bridge.update(bridge.ctx, layer->canvas, pixels, sizeof rgba, CANVAS_WIDTH * 4))
            return false;
        *last = *caption;
        layer->color = channel->color;
        layer->speakers = speakers;
        layer->width = content_width;
        layer->height = content_height;
    }
    return true;
}

static void paint(const vise_draw_api_v1 *draw, unsigned lane, Box area, float scale, float alpha)
{
    Layer *layer = layers + lane;
    if (alpha <= 0)
        return;
    float width = scale * CANVAS_WIDTH, height = scale * CANVAS_HEIGHT;
    float left = (lane >= DISPATCH && lane < PROGRAM) || lane >= LEAVING ? area.left : area.left + (area.width - width) / 2;
    float bottom = area.top + area.height;
    if (style.backdrop > 0 && draw->draw_rect) {
        draw->draw_rect(draw->ctx, area.left, area.top, area.width, area.height,
                        0.025f, 0.029f, 0.038f, style.backdrop * alpha, 3 * scale);
    }
    if (!bridge.draw(bridge.ctx, layer->canvas, left, bottom - height, width, height,
                     1, 1, 1, alpha)) {
        bridge.destroy(bridge.ctx, layer->canvas);
        *layer = (Layer){0};
    } else
        painted |= 1u << lane;
}

static float inside(float position, float length, float total)
{
    float margin = total * 0.025f;
    return fmaxf(margin, fminf(position, total - margin - length));
}

static bool intersects(Box first, Box second)
{
    return first.width && second.width && first.left < second.left + second.width &&
        second.left < first.left + first.width && first.top < second.top + second.height &&
        second.top < first.top + first.height;
}

static bool available(const Geometry *geometry, Box area, float margin)
{
    if (area.left < margin || area.top < geometry->height * 0.025f ||
        area.left + area.width > geometry->width - margin + 0.01f ||
        area.top + area.height > geometry->height * 0.975f + 0.01f)
        return false;
    for (unsigned lane = PRIMARY; lane <= PROGRAM; ++lane)
        if (intersects(area, geometry->occupied[lane]))
            return false;
    return true;
}

static bool place(const Geometry *geometry, Box *area, float margin)
{
    if (available(geometry, *area, margin))
        return true;
    float gap = 8 * geometry->height / 1080;
    float best = INFINITY;
    Box result = *area;
    for (unsigned lane = PRIMARY; lane <= PROGRAM; ++lane) {
        Box other = geometry->occupied[lane];
        if (!other.width)
            continue;
        Box options[] = {*area, *area, *area, *area};
        options[0].top = other.top - gap - area->height;
        options[1].top = other.top + other.height + gap;
        options[2].left = other.left + other.width + gap;
        options[3].left = other.left - gap - area->width;
        for (unsigned index = 0; index < sizeof options / sizeof *options; ++index) {
            Box candidate = options[index];
            float distance = fabsf(candidate.top - area->top) + fabsf(candidate.left - area->left);
            if (distance < best && available(geometry, candidate, margin)) {
                best = distance;
                result = candidate;
            }
        }
    }
    *area = result;
    return isfinite(best);
}

static Box measure(unsigned lane, float scale)
{
    return (Box){0, 0, (layers[lane].width + 36) * scale, (layers[lane].height + 16) * scale};
}

static float ease(uint64_t age, unsigned duration)
{
    if (age >= duration)
        return 1;
    float progress = (float)age / duration;
    return progress * progress * (3 - 2 * progress);
}

static void dispatch_stack(const vise_draw_api_v1 *draw, Geometry *geometry, Scene *scene)
{
    Channel *channel = scene->layout.channels + DISPATCHES;
    bool editing = scene->edit.open;
    bool hidden = !editing && (!channel->enabled || !channel->opacity);
    bool animate = scene->animate_dispatch && !editing;
    if (hidden || !animate || !was_animated ||
        viewport.width != geometry->width || viewport.height != geometry->height)
        memset(rows, 0, sizeof rows);
    was_animated = animate && !hidden;
    if (hidden)
        return;
    uint64_t now = scene->time_ms;
    unsigned order[DISPATCH_ROWS], count = 0;
    float opacity[DISPATCH_ROWS];
    for (unsigned slot = 0; slot < DISPATCH_ROWS; ++slot) {
        DispatchRow *row = rows + slot;
        unsigned lane = DISPATCH + slot;
        Caption *caption = scene->frame.lines + lane;
        if (caption->kind == OFFICER)
            caption->kind = OFFICER_RADIO;
        uint64_t id = scene->frame.dispatch_ids[slot];
        if (prepare(&layers[lane], caption, channel, scene->show_speakers)) {
            if (!id)
                id = slot + 1;
            if (id != row->id)
                *row = (DispatchRow){.id = id, .entered = now, .target = -1};
            row->last_seen = now;
            row->alpha = caption->alpha * (animate ? ease(now - row->entered + 16, 110) : 1);
            opacity[slot] = row->alpha;
        } else if (animate && row->id && layers[lane].canvas && now - row->last_seen < 100) {
            opacity[slot] = row->alpha * (1 - ease(now - row->last_seen, 100));
        } else {
            *row = (DispatchRow){0};
            continue;
        }
        unsigned rank = count++;
        while (rank && rows[order[rank - 1]].id > row->id) {
            order[rank] = order[rank - 1];
            --rank;
        }
        order[rank] = slot;
    }
    if (!count)
        return;
    float width = geometry->width, height = geometry->height;
    float unit = height / 1080 * channel->size / 32;
    float gap = 6 * height / 1080;
    float scale[DISPATCH_ROWS], target = 0, bottom = 0, widest = 0;
    Box boxes[DISPATCH_ROWS];
    for (unsigned rank = 0; rank < count; ++rank) {
        unsigned slot = order[rank], lane = DISPATCH + slot;
        DispatchRow *row = rows + slot;
        scale[slot] = fminf(unit, width * 0.32f / (layers[lane].width + 36));
        scale[slot] = fminf(scale[slot], height * 0.22f / (layers[lane].height + 16));
        Box area = measure(lane, scale[slot]);
        if (row->target != target) {
            row->origin = row->target < 0 ? target : row->offset;
            row->target = target;
            row->moved = now;
        }
        row->offset = row->origin + (target - row->origin) * ease(now - row->moved, 180);
        area.top = fmaxf(bottom, row->offset);
        row->offset = area.top;
        target += area.height + gap;
        bottom = area.top + area.height + gap;
        widest = fmaxf(widest, area.width);
        boxes[slot] = area;
    }
    float span = fminf(width * 0.32f, 660 * unit);
    Box block = {.width = widest, .height = bottom - gap};
    block.left = inside(width * channel->horizontal / 100 - span / 2, span, width);
    float anchor = unit * (bilingual(channel->language) ? 46 : 29);
    block.top = inside(height * channel->vertical / 100 - anchor, block.height, height);
    if (!editing && !place(geometry, &block, width * 0.025f))
        return;
    geometry->groups[DISPATCHES] = block;
    for (unsigned rank = 0; rank < count; ++rank) {
        unsigned slot = order[rank], lane = DISPATCH + slot;
        Box area = boxes[slot];
        area.left = block.left;
        area.top += block.top;
        geometry->occupied[lane] = area;
        float alpha = opacity[slot] * channel->opacity / 100;
        if (editing && (!channel->enabled || alpha < 0.2f))
            alpha = 0.23f;
        paint(draw, lane, area, scale[slot], alpha);
    }
}

static void subtitles(const vise_draw_api_v1 *draw, Geometry *geometry, Scene *scene, Box previous_secondary)
{
    float width = geometry->width, height = geometry->height;
    bool editing = scene->edit.open;
    const unsigned order[] = {PRIMARY, DISPATCH, SECONDARY, PROGRAM};
    for (unsigned index = 0; index < 4; ++index) {
        unsigned lane = order[index];
        if (lane == DISPATCH) {
            dispatch_stack(draw, geometry, scene);
            continue;
        }
        int group = lane == PROGRAM ? BROADCAST : DIALOGUE;
        Channel *channel = scene->layout.channels + group;
        Caption *caption = scene->frame.lines + lane;
        if ((!editing && (!channel->enabled || !channel->opacity)) ||
            !prepare(&layers[lane], caption, channel, scene->show_speakers))
            continue;
        float scale = height / 1080 * channel->size / 32;
        if (lane == SECONDARY)
            scale *= 0.9f;
        scale = fminf(scale, width * 0.76f / (layers[lane].width + 36));
        scale = fminf(scale, height * 0.24f / (layers[lane].height + 16));
        Box area = measure(lane, scale);
        area.left = inside(width * channel->horizontal / 100 - area.width / 2, area.width, width);
        area.top = inside(height * channel->vertical / 100 - area.height / 2, area.height, height);
        Box primary = geometry->groups[DIALOGUE];
        float gap = 6 * height / 1080;
        if (lane == SECONDARY && primary.width) {
            area.top = primary.top - area.height - gap;
            if (area.top < height * 0.025f)
                area.top = primary.top + primary.height + gap;
            if (area.top + area.height > height * 0.975f ||
                (channel->vertical >= 75 && area.top < height * 0.54f))
                continue;
        }
        if (!editing && lane == SECONDARY && !primary.width && previous_secondary.width)
            area.top = inside(previous_secondary.top + previous_secondary.height - area.height, area.height, height);
        if (!editing && !place(geometry, &area, width * 0.025f))
            continue;
        geometry->occupied[lane] = area;
        if (lane != SECONDARY || !primary.width)
            geometry->groups[group] = area;
        float alpha = caption->alpha * channel->opacity / 100;
        if (editing && (!channel->enabled || alpha < 0.2f))
            alpha = 0.23f;
        paint(draw, lane, area, scale, alpha);
    }
}

static float lyric_width(unsigned lane, float size)
{
    return (layers[lane].width + 18) * size + 18;
}

static void lyrics(const vise_draw_api_v1 *draw, Geometry *geometry, Scene *scene)
{
    Channel *channel = &scene->layout.channels[SONG];
    bool editing = scene->edit.open;
    if ((!editing && (!channel->enabled || !channel->opacity)) || !scene->frame.lines[ACTIVE].alpha)
        return;
    float shift = scene->frame.shift;
    float unit = geometry->height / 1080 * channel->size / 32;
    float sizes[LANE_COUNT] = {0};
    float accents[LANE_COUNT] = {0};
    accents[LEAVING] = 0.42f * shift;
    accents[PREVIOUS] = 0.42f + 0.58f * shift;
    accents[ACTIVE] = 1 - 0.5f * shift;
    accents[UPCOMING] = 0.5f * (1 - shift);
    float total = 0, widest = 0, old_width = 0, new_width = 0;
    for (unsigned lane = LEAVING; lane <= UPCOMING; ++lane) {
        if (accents[lane] <= 0 || !prepare(&layers[lane], &scene->frame.lines[lane], channel, false))
            continue;
        sizes[lane] = lane == ACTIVE ? 1 - 0.17f * shift : lane == PREVIOUS ? 0.83f + 0.17f * shift : 0.83f;
        total += sizes[lane] * (layers[lane].height + 16);
        widest = fmaxf(widest, lyric_width(lane, sizes[lane]));
        if (lane != UPCOMING)
            old_width = fmaxf(old_width, lyric_width(lane, lane == PREVIOUS ? 1 : 0.83f));
        if (lane != LEAVING)
            new_width = fmaxf(new_width, lyric_width(lane, lane == ACTIVE ? 1 : 0.83f));
    }
    if (!sizes[ACTIVE])
        return;
    unit = fminf(unit, geometry->width * 0.32f / widest);
    unit = fminf(unit, geometry->height * 0.54f / (total + 24));
    float gap = 8 * unit;
    Box boxes[LANE_COUNT] = {0};
    float span = (new_width + (old_width - new_width) * shift) * unit;
    float width = geometry->width;
    float align = fmaxf(-1, fminf(1, (channel->horizontal - 50) / 32.0f));
    float padding = 18 * unit;
    float margin = fmaxf(0, width * 0.015f - padding);
    float anchor = width * channel->horizontal / 100 + align * (width * 0.16f + padding);
    float desired = fminf(anchor - span * (align + 1) / 2, width - margin - span);
    float left = fmaxf(margin, fminf(desired, width - margin - widest * unit));
    float inset = shift > 0 ? fmaxf(0, desired - left) : 0;
    float cursor = 0;
    for (unsigned lane = LEAVING; lane <= UPCOMING; ++lane) {
        if (!sizes[lane])
            continue;
        boxes[lane] = measure(lane, unit * sizes[lane]);
        boxes[lane].left = (1 - sizes[lane]) * 18 * unit;
        boxes[lane].left += fminf(inset, fmaxf(0, widest * unit - boxes[lane].width - boxes[lane].left));
        boxes[lane].top = cursor;
        cursor += boxes[lane].height + gap;
    }
    float center = boxes[ACTIVE].top + boxes[ACTIVE].height / 2;
    if (sizes[PREVIOUS])
        center -= shift * (center - boxes[PREVIOUS].top - boxes[PREVIOUS].height / 2);
    float top = inside(geometry->height * channel->vertical / 100 - center, cursor - gap, geometry->height);
    Box block = {left, top, widest * unit, cursor - gap};
    if (!editing && !place(geometry, &block, margin))
        return;
    geometry->groups[SONG] = block;
    float opacity = channel->opacity / 100.0f;
    if (editing && (!channel->enabled || opacity < 0.2f))
        opacity = 0.23f;
    for (unsigned lane = LEAVING; lane <= UPCOMING; ++lane) {
        if (!sizes[lane])
            continue;
        boxes[lane].left += block.left;
        boxes[lane].top += block.top;
        paint(draw, lane, boxes[lane], unit * sizes[lane],
              opacity * accents[lane] * scene->frame.lines[lane].alpha);
    }
}

static bool upload_panel(uint32_t canvas, uint8_t alpha)
{
    GdiFlush();
    for (unsigned pos = 0; pos < CANVAS_HEIGHT * CANVAS_WIDTH; ++pos) {
        uint32_t rgb = mask[pos];
        rgba[4 * pos] = (uint8_t)(rgb >> 16);
        rgba[4 * pos + 1] = (uint8_t)(rgb >> 8);
        rgba[4 * pos + 2] = (uint8_t)rgb;
        rgba[4 * pos + 3] = rgb ? alpha : 0;
    }
    return bridge.update(bridge.ctx, canvas, rgba, sizeof rgba, CANVAS_WIDTH * 4);
}

static void diagnostics(const Geometry *geometry, const TraceView *view)
{
    if (!view->visible || !create_surface())
        return;
    if (!monitor)
        monitor = bridge.create(bridge.ctx, CANVAS_WIDTH, CANVAS_HEIGHT);
    if (!monitor)
        return;
    if (memcmp(view, &last_trace, sizeof *view)) {
        memset(mask, 0, sizeof rgba);
        mask_top = rgba_top = 0;
        mask_bottom = rgba_bottom = CANVAS_HEIGHT;
        panel_trace(context, fonts[4], fonts[2], view);
        if (!upload_panel(monitor, 229))
            return;
        last_trace = *view;
    }
    float scale = fminf(geometry->height / 1080, geometry->width * 0.46f / TRACE_WIDTH);
    float margin = geometry->width * 0.025f;
    Box area = {margin, geometry->height * 0.37f, TRACE_WIDTH * scale, TRACE_HEIGHT * scale};
    Box original = area;
    if (!place(geometry, &area, margin) || intersects(area, geometry->groups[SONG])) {
        area = original;
        for (unsigned slot = 0; slot < 4; ++slot) {
            Box candidate = original;
            candidate.top = geometry->height * (slot < 2 ? 0.06f : 0.66f);
            if (slot % 2)
                candidate.left = geometry->width - margin - candidate.width;
            if (available(geometry, candidate, margin) && !intersects(candidate, geometry->groups[SONG])) {
                area = candidate;
                break;
            }
        }
    }
    if (!bridge.draw(bridge.ctx, monitor, area.left, area.top, CANVAS_WIDTH * scale, CANVAS_HEIGHT * scale,
                     1, 1, 1, 1)) {
        bridge.destroy(bridge.ctx, monitor);
        monitor = 0;
        last_trace.visible = false;
    }
}

static bool same_editor_view(const EditorView *first, const EditorView *second)
{
    return first->open == second->open && first->undo == second->undo &&
        first->redo == second->redo && first->failed == second->failed &&
        first->cursor == second->cursor && first->group == second->group &&
        first->hover == second->hover && first->panel_x == second->panel_x &&
        first->panel_y == second->panel_y && first->mouse_x == second->mouse_x &&
        first->mouse_y == second->mouse_y;
}

static bool same_channel(const Channel *first, const Channel *second)
{
    return first->horizontal == second->horizontal && first->vertical == second->vertical &&
        first->size == second->size && first->opacity == second->opacity &&
        first->language == second->language && first->enabled == second->enabled &&
        first->color == second->color;
}

static void tools(const vise_draw_api_v1 *draw, const Geometry *geometry, const Scene *scene)
{
    if (!create_surface())
        return;
    EditorView view = scene->edit;
    Channel channel = scene->layout.channels[view.group];
    Box panel = editor_panel(&view, geometry);
    panel_selection(draw, geometry, &view);
    view.mouse_x = view.mouse_y = view.panel_x = view.panel_y = 0;
    if (!toolbox)
        toolbox = bridge.create(bridge.ctx, CANVAS_WIDTH, CANVAS_HEIGHT);
    if (!toolbox)
        return;
    if (!same_editor_view(&last_view, &view) || !same_channel(&last_channel, &channel)) {
        memset(mask, 0, sizeof rgba);
        mask_top = rgba_top = 0;
        mask_bottom = rgba_bottom = CANVAS_HEIGHT;
        panel_render(context, fonts[4], fonts[2], &view, &channel);
        if (!upload_panel(toolbox, 249))
            return;
        last_view = view;
        last_channel = channel;
    }
    float scale = panel.width / PANEL_WIDTH;
    if (!bridge.draw(bridge.ctx, toolbox, panel.left, panel.top, CANVAS_WIDTH * scale,
                     CANVAS_HEIGHT * scale, 1, 1, 1, 1)) {
        bridge.destroy(bridge.ctx, toolbox);
        toolbox = 0;
        last_view.open = false;
    }
    panel_cursor(draw, &scene->edit);
}

void VISE_CALL hud_draw(void *user, const vise_draw_api_v1 *draw)
{
    (void)user;
    if (!draw || draw->size < sizeof *draw || draw->viewport_width <= 0 || draw->viewport_height <= 0)
        return;
    AcquireSRWLockShared(&lifecycle);
    if (!hud_ready) {
        ReleaseSRWLockShared(&lifecycle);
        return;
    }
    AcquireSRWLockShared(&guard);
    Scene scene = current;
    Box previous_secondary = viewport.width == draw->viewport_width && viewport.height == draw->viewport_height
        ? viewport.occupied[SECONDARY] : (Box){0};
    ReleaseSRWLockShared(&guard);
    Geometry geometry = {.width = draw->viewport_width, .height = draw->viewport_height};
    painted = 0;
    subtitles(draw, &geometry, &scene, previous_secondary);
    lyrics(draw, &geometry, &scene);
    PaintTrace result = {0};
    if (scene.edit.open)
        tools(draw, &geometry, &scene);
    else if (scene.trace.enabled) {
        diagnostics(&geometry, &scene.trace);
        result.time = scene.time_ms;
        result.painted = painted;
        for (unsigned lane = 0; lane < LANE_COUNT; ++lane) {
            if (scene.frame.lines[lane].alpha <= 0 || lane == LEAVING || lane == PREVIOUS || lane == UPCOMING)
                continue;
            unsigned group = lane < DISPATCH ? DIALOGUE : lane < PROGRAM ? DISPATCHES : lane == PROGRAM ? BROADCAST : SONG;
            Channel channel = scene.layout.channels[group];
            result.expected |= 1u << lane;
            if (!channel.enabled || !channel.opacity)
                result.disabled |= 1u << lane;
        }
    }
    AcquireSRWLockExclusive(&guard);
    viewport = geometry;
    receipt = result;
    ReleaseSRWLockExclusive(&guard);
    ReleaseSRWLockShared(&lifecycle);
}

void hud_close(void)
{
    AcquireSRWLockExclusive(&lifecycle);
    hud_ready = false;
    memset(rows, 0, sizeof rows);
    was_animated = false;
    if (toolbox && bridge.destroy)
        bridge.destroy(bridge.ctx, toolbox);
    if (monitor)
        bridge.destroy(bridge.ctx, monitor);
    monitor = 0;
    last_trace.visible = false;
    receipt = (PaintTrace){0};
    toolbox = 0;
    last_view = (EditorView){0};
    last_channel = (Channel){0};
    for (unsigned index = 0; index < LANE_COUNT; ++index) {
        if (layers[index].canvas && bridge.destroy)
            bridge.destroy(bridge.ctx, layers[index].canvas);
        layers[index] = (Layer){0};
    }
    if (context) {
        SelectObject(context, old_bitmap);
        SelectObject(context, old_font);
        DeleteObject(bitmap);
        for (unsigned index = 0; index < 9; ++index)
            DeleteObject(fonts[index]);
        DeleteDC(context);
        context = NULL;
    }
    bridge = (CanvasBridge){0};
    mask_top = rgba_top = 0;
    mask_bottom = rgba_bottom = CANVAS_HEIGHT;
    AcquireSRWLockExclusive(&guard);
    current = (Scene){0};
    viewport = (Geometry){0};
    ReleaseSRWLockExclusive(&guard);
    ReleaseSRWLockExclusive(&lifecycle);
}
