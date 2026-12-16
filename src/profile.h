#pragma once
#include <stddef.h>

int profile_read(const wchar_t *runner);
void profile_watch(const wchar_t *runner);
int profile_speakers(void);
void profile_stop(void);
