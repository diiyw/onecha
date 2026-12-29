#include <jni.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

uint64_t OnixHostCommand(void);
int OnixHostTextEditFlags(void);
int OnixHostTextEditValue(uint16_t *buffer, int capacity);
void OnixHostSetWindowInsets(float top, float keyboard);
void OnixHostSetTimeZone(const char *identifier, int offsetSeconds);
int OnixHostFrameFlags(void);
void OnixHostWorkspaceBack(void);
int OnixHostWebMenu(float *out);
uint64_t OnixHostSetBackground(int background);
char *OnixHostNextReply(uint64_t token);
void OnixHostOpenReply(const char *id);
int OnixHostImageTouch(int start, int count, float x, float y, float x2, float y2);
int OnixHostCommandText(char *buffer, int capacity);
void OnixHostComplete(uint64_t sequence, int status, const char *text, const char *data, int length);

static char *onix_host_string(JNIEnv *env, jstring value) {
	if (value == NULL) {
		return NULL;
	}
	const char *chars = (*env)->GetStringUTFChars(env, value, NULL);
	if (chars == NULL) {
		return NULL;
	}
	char *copy = strdup(chars);
	(*env)->ReleaseStringUTFChars(env, value, chars);
	return copy;
}

JNIEXPORT jlong JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_setBackground(JNIEnv *env, jclass clazz, jboolean background) {
	(void)env;
	(void)clazz;
	return (jlong)OnixHostSetBackground(background);
}

JNIEXPORT jstring JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_nextReply(JNIEnv *env, jclass clazz, jlong token) {
	(void)clazz;
	char *id = OnixHostNextReply((uint64_t)token);
	if (id == NULL) return NULL;
	jstring value = (*env)->NewStringUTF(env, id);
	free(id);
	return value;
}

JNIEXPORT void JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_openReply(JNIEnv *env, jclass clazz, jstring value) {
	(void)clazz;
	char *id = onix_host_string(env, value);
	if (id != NULL) {
		OnixHostOpenReply(id);
		free(id);
	}
}

JNIEXPORT jlong JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_nativeHostCommand(JNIEnv *env, jclass clazz) {
	(void)env;
	(void)clazz;
	return (jlong)OnixHostCommand();
}

JNIEXPORT jint JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_textEditFlags(JNIEnv *env, jclass clazz) {
	(void)env;
	(void)clazz;
	return (jint)OnixHostTextEditFlags();
}

JNIEXPORT void JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_setWindowInsets(JNIEnv *env, jclass clazz, jfloat top, jfloat keyboard) {
	(void)env;
	(void)clazz;
	OnixHostSetWindowInsets(top, keyboard);
}

JNIEXPORT jboolean JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_imageTouch(JNIEnv *env, jclass clazz, jboolean start, jint count,
                                            jfloat x, jfloat y, jfloat x2, jfloat y2) {
	(void)env;
	(void)clazz;
	return OnixHostImageTouch(start, count, x, y, x2, y2) ? JNI_TRUE : JNI_FALSE;
}

JNIEXPORT jboolean JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_webMenu(JNIEnv *env, jclass clazz, jfloatArray out) {
	(void)clazz;
	float rect[5];
	if (!OnixHostWebMenu(rect)) return JNI_FALSE;
	(*env)->SetFloatArrayRegion(env, out, 0, 5, rect);
	return JNI_TRUE;
}

JNIEXPORT void JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_workspaceBack(JNIEnv *env, jclass clazz) {
	(void)env;
	(void)clazz;
	OnixHostWorkspaceBack();
}

JNIEXPORT jint JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_frameFlags(JNIEnv *env, jclass clazz) {
	(void)env;
	(void)clazz;
	return (jint)OnixHostFrameFlags();
}

JNIEXPORT void JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_setTimeZone(JNIEnv *env, jclass clazz, jstring identifier, jint offsetSeconds) {
	(void)clazz;
	char *name = onix_host_string(env, identifier);
	OnixHostSetTimeZone(name, offsetSeconds);
	free(name);
}

JNIEXPORT jstring JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_textEditValue(JNIEnv *env, jclass clazz) {
	(void)clazz;
	const int length = OnixHostTextEditValue(NULL, 0);
	if (length <= 0) {
		return (*env)->NewStringUTF(env, "");
	}
	jchar *buffer = malloc((size_t)length * sizeof(*buffer));
	if (buffer == NULL) {
		return NULL;
	}
	const int written = OnixHostTextEditValue(buffer, length);
	jstring value = (*env)->NewString(env, buffer, written);
	free(buffer);
	return value;
}

JNIEXPORT jstring JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_nativeHostCommandText(JNIEnv *env, jclass clazz) {
	(void)clazz;
	int length = OnixHostCommandText(NULL, 0);
	if (length <= 0) {
		return (*env)->NewStringUTF(env, "");
	}
	char *buffer = (char *)malloc((size_t)length + 1);
	if (buffer == NULL) {
		return (*env)->NewStringUTF(env, "");
	}
	int written = OnixHostCommandText(buffer, length);
	buffer[written < 0 ? 0 : written] = '\0';
	jstring value = (*env)->NewStringUTF(env, buffer);
	free(buffer);
	return value;
}

JNIEXPORT void JNICALL
__JNI_PACKAGE_PREFIX__OneachNative_nativeHostComplete(JNIEnv *env, jclass clazz, jlong sequence, jint status, jstring text, jbyteArray data, jint length) {
	(void)clazz;
	char *message = onix_host_string(env, text);
	char *bytes = NULL;
	if (data != NULL && length > 0) {
		bytes = (char *)malloc((size_t)length);
		if (bytes != NULL) {
			(*env)->GetByteArrayRegion(env, data, 0, length, (jbyte *)bytes);
		} else {
			length = 0;
		}
	}
	OnixHostComplete((uint64_t)sequence, (int)status, message, bytes, (int)length);
	free(message);
	free(bytes);
}
