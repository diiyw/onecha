#pragma once

#include "../libonix.h"

void OnixHostDidEnterForeground(void);
uint64_t OnixHostSetBackground(int background);
char *OnixHostNextReply(uint64_t token);
void OnixHostOpenReply(const char *id);
int OnixHostImageTouch(int start, int count, float x, float y, float x2, float y2);
void OnixHostSetTimeZone(const char *identifier, int offsetSeconds);
uint64_t OnixHostCommand(void);
int OnixHostCommandText(char *buffer, int capacity);
void OnixHostComplete(uint64_t sequence, int status, const char *text, const char *data, int length);
int OnixHostTextEditFlags(void);
int OnixHostTextEditValue(uint16_t *buffer, int capacity);
int OnixHostWebMenu(float *out);
void OnixHostWebLoaded(uint64_t revision, int success);
char *OnixHostWebPreview(uint64_t *revision, float *frame);
