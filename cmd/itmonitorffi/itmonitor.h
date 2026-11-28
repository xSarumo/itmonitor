#ifndef ITMONITOR_FFI_H
#define ITMONITOR_FFI_H
#ifdef __cplusplus
extern "C" {
#endif
int ItmonitorABIVersion(void);
/* Accepts UTF-8 JSON. Length excludes any terminating NUL.
 * Returns owned, NUL-terminated JSON: {"data":...} or {"error":"..."}.
 * Release with ItmonitorFree. Call outside the UI isolate.
 * Fields: op, directory (local demo), origin and password (server),
 * day (lessons), body (mutation). */
char *ItmonitorCall(char *input, int length);
void ItmonitorFree(void *output);
#ifdef __cplusplus
}
#endif
#endif
