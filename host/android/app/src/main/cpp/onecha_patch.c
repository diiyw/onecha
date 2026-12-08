#include <jni.h>
#include "file_for_patch.h"
#include "libHDiffPatch/HPatch/patch.h"

#define _CompressPlugin_zlib
#include "decompress_plugin_demo.h"

static hpatch_BOOL apply_patch(const char *old_path, const char *diff_path,
                              const char *new_path, hpatch_StreamPos_t expected_size) {
    hpatch_TFileStreamInput old_file, diff_file;
    hpatch_TFileStreamOutput new_file;
    hpatch_TFileStreamInput_init(&old_file);
    hpatch_TFileStreamInput_init(&diff_file);
    hpatch_TFileStreamOutput_init(&new_file);
    hpatch_compressedDiffInfo info;
    hpatch_TDecompress zlib = zlibDecompressPlugin;

    hpatch_BOOL ok = hpatch_TFileStreamInput_open(&old_file, old_path)
        && hpatch_TFileStreamInput_open(&diff_file, diff_path)
        && getCompressedDiffInfo(&info, &diff_file.base)
        && info.oldDataSize == old_file.base.streamSize
        && info.newDataSize == expected_size
        && (!info.compressedCount || zlib.is_can_open(info.compressType))
        && hpatch_TFileStreamOutput_open(&new_file, new_path, expected_size)
        && patch_decompress(&new_file.base, &old_file.base, &diff_file.base,
                            info.compressedCount ? &zlib : NULL);
    if (!hpatch_TFileStreamOutput_close(&new_file)) {
        ok = hpatch_FALSE;
    }
    hpatch_TFileStreamInput_close(&old_file);
    hpatch_TFileStreamInput_close(&diff_file);
    return ok;
}

JNIEXPORT jboolean JNICALL
__JNI_PACKAGE_PREFIX__OnechaUpdater_applyPatch(JNIEnv *env, jclass clazz, jstring old_file,
                                               jstring patch_file, jstring new_file, jlong size) {
    (void)clazz;
    const char *old_path = (*env)->GetStringUTFChars(env, old_file, NULL);
    const char *patch_path = (*env)->GetStringUTFChars(env, patch_file, NULL);
    const char *new_path = (*env)->GetStringUTFChars(env, new_file, NULL);
    jboolean ok = size > 0 && old_path && patch_path && new_path
        && apply_patch(old_path, patch_path, new_path, (hpatch_StreamPos_t)size);
    if (new_path) (*env)->ReleaseStringUTFChars(env, new_file, new_path);
    if (patch_path) (*env)->ReleaseStringUTFChars(env, patch_file, patch_path);
    if (old_path) (*env)->ReleaseStringUTFChars(env, old_file, old_path);
    return ok;
}
