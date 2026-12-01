# The Go library exports this JNI method under its original class and method names.
-keepclasseswithmembernames class ru.itmonitor.app.ItmonitorService {
    private native byte[] callGo(byte[]);
}
