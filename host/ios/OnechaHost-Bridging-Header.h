#pragma once

#include "../libonix.h"

void OnixHostDidEnterForeground(void);
uint64_t OnixHostCommand(void);
int OnixHostCommandText(char *buffer, int capacity);
void OnixHostComplete(uint64_t sequence, int status, const char *text, const char *data, int length);
int OnixHostTextEditFlags(void);
int OnixHostTextEditValue(uint16_t *buffer, int capacity);
