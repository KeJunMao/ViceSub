#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <ctype.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include "profile.h"

static PTP_TIMER monitor;
static wchar_t directory[1024];
static LONG speakers = -1;

static int read_field(const char *json)
{
    const char field[] = "\"$0xf8175bd0\"";
    const char *key = strstr(json, field);
    if (!key || strstr(key + sizeof field - 1, field))
        return -1;
    const char *value = key + sizeof field - 1;
    while (isspace((unsigned char)*value))
        ++value;
    if (*value++ != ':')
        return -1;
    while (isspace((unsigned char)*value))
        ++value;
    int result = !strncmp(value, "true", 4) ? 1 : !strncmp(value, "false", 5) ? 0 : -1;
    if (result < 0)
        return -1;
    value += result ? 4 : 5;
    while (isspace((unsigned char)*value))
        ++value;
    return *value == ',' || *value == '}' ? result : -1;
}

static int read_save(const wchar_t *path)
{
    HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                              NULL, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, NULL);
    if (file == INVALID_HANDLE_VALUE)
        return -1;
    LARGE_INTEGER size;
    DWORD header[8], read;
    int result = -1;
    if (GetFileSizeEx(file, &size) && size.QuadPart <= 262144 &&
        ReadFile(file, header, sizeof header, &read, NULL) && read == sizeof header &&
        !memcmp(header, "ASAV", 4) && header[5] >= sizeof header && header[5] < header[7] &&
        size.QuadPart == header[7] && SetFilePointer(file, (LONG)header[5], NULL, FILE_BEGIN) == header[5]) {
        DWORD length = header[7] - header[5];
        char *json = HeapAlloc(GetProcessHeap(), 0, length + 1);
        if (json) {
            if (ReadFile(file, json, length, &read, NULL) && read == length && json[0] == '{') {
                json[length] = 0;
                result = read_field(json);
            }
            HeapFree(GetProcessHeap(), 0, json);
        }
    }
    CloseHandle(file);
    return result;
}

static int find_profile(const wchar_t *root, unsigned level, int *profiles)
{
    static const wchar_t *patterns[] = {L"*", L"*", L"SettingsProfileSettings~*", L"v*"};
    wchar_t pattern[1024], path[1024];
    if (swprintf(pattern, 1024, L"%ls\\%ls", root, patterns[level]) < 0)
        return -1;
    WIN32_FIND_DATAW entry;
    HANDLE search = FindFirstFileW(pattern, &entry);
    if (search == INVALID_HANDLE_VALUE)
        return -1;
    int result = -1;
    unsigned long newest = 0;
    do {
        if (!(entry.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) ||
            (entry.dwFileAttributes & FILE_ATTRIBUTE_REPARSE_POINT) || entry.cFileName[0] == L'.')
            continue;
        if (level == 3) {
            wchar_t *end;
            unsigned long version = wcstoul(entry.cFileName + 1, &end, 10);
            if (*end || version <= newest)
                continue;
            newest = version;
            if (swprintf(path, 1024, L"%ls\\%ls\\0", root, entry.cFileName) < 0)
                continue;
            result = read_save(path);
        } else if (swprintf(path, 1024, L"%ls\\%ls", root, entry.cFileName) > 0) {
            int found = find_profile(path, level + 1, profiles);
            if (found >= 0)
                result = found;
        }
    } while (*profiles <= 1 && FindNextFileW(search, &entry));
    FindClose(search);
    if (level == 3 && newest)
        ++*profiles;
    return result;
}

static int read_saves(const wchar_t *saves)
{
    int profiles = 0;
    int result = find_profile(saves, 0, &profiles);
    return profiles == 1 ? result : -1;
}

int profile_read(const wchar_t *runner)
{
    wchar_t saves[1024];
    if (swprintf(saves, 1024, L"%ls\\data\\7952987A\\saves", runner) > 0 &&
        GetFileAttributesW(saves) != INVALID_FILE_ATTRIBUTES)
        return read_saves(saves);
    wchar_t data_dir[900];
    DWORD length = GetEnvironmentVariableW(L"LARP_DATA_DIR", data_dir, 900);
    if (length > 0 && length < 900 && swprintf(saves, 1024, L"%ls\\7952987A\\saves", data_dir) > 0 &&
        GetFileAttributesW(saves) != INVALID_FILE_ATTRIBUTES)
        return read_saves(saves);
    const wchar_t *separator = wcsrchr(runner, L'\\');
    if (separator && !_wcsicmp(separator + 1, L"bin")) {
        size_t prefix = (size_t)(separator - runner);
        if (prefix > 0 && prefix < 900 &&
            swprintf(saves, 1024, L"%.*ls\\data\\7952987A\\saves", (int)prefix, runner) > 0)
            return read_saves(saves);
    }
    return -1;
}

static void CALLBACK refresh(PTP_CALLBACK_INSTANCE instance, void *argument, PTP_TIMER timer)
{
    (void)instance;
    (void)argument;
    (void)timer;
    InterlockedExchange(&speakers, profile_read(directory));
}

void profile_watch(const wchar_t *runner)
{
    if (swprintf(directory, 1024, L"%ls", runner) < 0)
        return;
    monitor = CreateThreadpoolTimer(refresh, NULL, NULL);
    if (monitor) {
        FILETIME immediately = {0};
        SetThreadpoolTimer(monitor, &immediately, 4000, 250);
    }
}

int profile_speakers(void)
{
    return (int)InterlockedCompareExchange(&speakers, 0, 0);
}

void profile_stop(void)
{
    if (monitor) {
        SetThreadpoolTimer(monitor, NULL, 0, 0);
        WaitForThreadpoolTimerCallbacks(monitor, TRUE);
        CloseThreadpoolTimer(monitor);
        monitor = NULL;
    }
    InterlockedExchange(&speakers, -1);
}
