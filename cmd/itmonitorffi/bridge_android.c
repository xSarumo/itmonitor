#include <jni.h>
#include <string.h>
#include "_cgo_export.h"

JNIEXPORT jbyteArray JNICALL Java_ru_itmonitor_app_ItmonitorService_callGo(
    JNIEnv *env, jobject service, jbyteArray input) {
    jsize length = (*env)->GetArrayLength(env, input);
    jbyte *bytes = (*env)->GetByteArrayElements(env, input, NULL);
    if (!bytes) return NULL;
    char *reply = ItmonitorCall((char *)bytes, length);
    (*env)->ReleaseByteArrayElements(env, input, bytes, JNI_ABORT);
    if (!reply) return NULL;
    jsize size = (jsize)strlen(reply);
    jbyteArray result = (*env)->NewByteArray(env, size);
    if (result) (*env)->SetByteArrayRegion(env, result, 0, size, (jbyte *)reply);
    ItmonitorFree(reply);
    return result;
}
