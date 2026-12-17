#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdint.h>
#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <string.h>

enum { WIDTH = 1024, HEIGHT = 256, LIMIT = 16, SCREEN_WIDTH = 1920, SCREEN_HEIGHT = 1080 };
static uint8_t textures[LIMIT][WIDTH * HEIGHT * 4];
static uint32_t screen[SCREEN_HEIGHT][SCREEN_WIDTH];
static unsigned uploads, draws, created, destroyed;
static float opacities[LIMIT];
static int left_edges[LIMIT];
static int rightmost;
static int screen_width, screen_height;
static uint32_t bridge_bytes = 240;

__declspec(dllexport) void set_bridge_size(uint32_t bytes)
{
    bridge_bytes = bytes;
}

__declspec(dllexport) void begin_frame(int width, int height)
{
    draws = 0;
    rightmost = 0;
    screen_width = width;
    screen_height = height;
    if (width == SCREEN_WIDTH && height == SCREEN_HEIGHT)
        for (unsigned row = 0; row < SCREEN_HEIGHT; ++row)
            for (unsigned col = 0; col < SCREEN_WIDTH; ++col)
                screen[row][col] = 0xff303e4a;
}

__declspec(dllexport) void end_frame(unsigned expected, const char *path)
{
    if (draws != expected)
        fprintf(stderr, "Expected %u layers, painted %u at %dx%d\n", expected, draws, screen_width, screen_height);
    assert(draws == expected);
    if (!path)
        return;
    assert(screen_width == SCREEN_WIDTH && screen_height == SCREEN_HEIGHT);
    FILE *file = fopen(path, "wb");
    assert(file);
    BITMAPFILEHEADER header = {.bfType = 0x4d42, .bfOffBits = 54, .bfSize = 54 + sizeof screen};
    BITMAPINFOHEADER bitmap = {.biSize = 40, .biWidth = SCREEN_WIDTH, .biHeight = -SCREEN_HEIGHT,
        .biPlanes = 1, .biBitCount = 32, .biCompression = BI_RGB};
    fwrite(&header, sizeof header, 1, file);
    fwrite(&bitmap, sizeof bitmap, 1, file);
    fwrite(screen, sizeof screen, 1, file);
    fclose(file);
}

__declspec(dllexport) float draw_opacity(unsigned index)
{
    assert(index < draws);
    return opacities[index];
}

__declspec(dllexport) int right_gap(void)
{
    return screen_width - rightmost - 1;
}

__declspec(dllexport) int draw_left(unsigned index)
{
    assert(index < draws);
    return left_edges[index];
}

__declspec(dllexport) unsigned upload_count(void)
{
    return uploads;
}

__declspec(dllexport) void paint_rect(void *ctx, float left, float top, float width, float height,
                                      float red, float green, float blue, float alpha, float rounding)
{
    (void)ctx;
    (void)rounding;
    if (screen_width != SCREEN_WIDTH || screen_height != SCREEN_HEIGHT)
        return;
    for (int row = max(0, (int)top); row < min(SCREEN_HEIGHT, (int)(top + height)); ++row) {
        for (int col = max(0, (int)left); col < min(SCREEN_WIDTH, (int)(left + width)); ++col) {
            uint8_t *target = (uint8_t *)&screen[row][col];
            float components[] = {blue, green, red};
            for (int channel = 0; channel < 3; ++channel)
                target[channel] = (uint8_t)(255 * components[channel] * alpha + target[channel] * (1 - alpha));
        }
    }
}

__declspec(dllexport) void outline(void *ctx, float left, float top, float width, float height,
                                  float red, float green, float blue, float alpha, float rounding, float thickness)
{
    paint_rect(ctx, left, top, width, thickness, red, green, blue, alpha, rounding);
    paint_rect(ctx, left, top + height, width, thickness, red, green, blue, alpha, rounding);
    paint_rect(ctx, left, top, thickness, height, red, green, blue, alpha, rounding);
    paint_rect(ctx, left + width, top, thickness, height, red, green, blue, alpha, rounding);
}

static uint32_t create(void *ctx, uint32_t width, uint32_t height)
{
    assert(!ctx && width == WIDTH && height == HEIGHT && created < LIMIT);
    return ++created;
}

static int update(void *ctx, uint32_t id, const uint8_t *pixels, size_t count, uint32_t stride)
{
    assert(!ctx && id && id <= created && stride == WIDTH * 4 && count == stride * HEIGHT && pixels);
    memcpy(textures[id - 1], pixels, count);
    ++uploads;
    return 1;
}

static int draw(void *ctx, uint32_t id, float left, float top, float width, float height,
                float red, float green, float blue, float alpha)
{
    assert(!ctx && id && id <= created && width > 0 && height > 0 && fabsf(width - 4 * height) < 0.01f);
    assert(red == 1 && green == 1 && blue == 1 && alpha > 0 && alpha <= 1);
    unsigned visible = 0;
    int leftmost = screen_width;
    for (int row = 0; row < (int)height; ++row) {
        for (int col = 0; col < (int)width; ++col) {
            unsigned source = (unsigned)(row * HEIGHT / height) * WIDTH + (unsigned)(col * WIDTH / width);
            const uint8_t *pixel = textures[id - 1] + source * 4;
            if (!pixel[3])
                continue;
            ++visible;
            int horizontal = (int)roundf(left + col), vertical = (int)roundf(top + row);
            assert(horizontal >= 0 && horizontal < screen_width && vertical >= 0 && vertical < screen_height);
            if (horizontal > rightmost)
                rightmost = horizontal;
            if (horizontal < leftmost)
                leftmost = horizontal;
            if (screen_width != SCREEN_WIDTH || screen_height != SCREEN_HEIGHT)
                continue;
            uint8_t *target = (uint8_t *)&screen[vertical][horizontal];
            float opacity = alpha * pixel[3] / 255;
            for (int channel = 0; channel < 3; ++channel)
                target[channel] = (uint8_t)(pixel[2 - channel] * opacity + target[channel] * (1 - opacity));
        }
    }
    assert(visible > 10);
    assert(draws < LIMIT);
    left_edges[draws] = leftmost;
    opacities[draws++] = alpha;
    return 1;
}

static void destroy(void *ctx, uint32_t id)
{
    assert(!ctx && id && id <= created && uploads >= created);
    ++destroyed;
}

__declspec(dllexport) int vise_core_get_ui_bridge(void *output, uint32_t size)
{
    assert(size == 208 && created == destroyed);
    created = destroyed = uploads = 0;
    uint32_t copied = min(size, bridge_bytes);
    uintptr_t table[30] = {copied};
    table[22] = (uintptr_t)create;
    table[23] = (uintptr_t)update;
    table[24] = (uintptr_t)draw;
    table[25] = (uintptr_t)destroy;
    memcpy(output, table, copied);
    return 1;
}
