import 'dart:convert';
import 'dart:ffi';
import 'dart:io';
import 'dart:isolate';

import 'package:ffi/ffi.dart';

typedef NativeCall = Pointer<Utf8> Function(Pointer<Utf8>, Int32);
typedef DartCall = Pointer<Utf8> Function(Pointer<Utf8>, int);
typedef NativeFree = Void Function(Pointer<Void>);

dynamic nativeCall(Map<String, dynamic> input) {
  final lib = Platform.isIOS
      ? DynamicLibrary.process()
      : DynamicLibrary.open(
          Platform.environment['ITMONITOR_LIBRARY'] ?? 'libitmonitor.so',
        );
  if (lib.lookupFunction<Int32 Function(), int Function()>(
        'ItmonitorABIVersion',
      )() !=
      1) {
    throw StateError('Несовместимая версия ядра Go');
  }
  final invoke = lib.lookupFunction<NativeCall, DartCall>('ItmonitorCall');
  final release = lib.lookupFunction<NativeFree, void Function(Pointer<Void>)>(
    'ItmonitorFree',
  );
  final json = jsonEncode(input);
  final pointer = json.toNativeUtf8();
  try {
    final reply = invoke(pointer, utf8.encode(json).length);
    if (reply == nullptr) throw StateError('Ядро не ответило');
    try {
      final decoded = jsonDecode(reply.toDartString()) as Map<String, dynamic>;
      if (decoded['error'] case final String message) throw ItmonitorError(message);
      return decoded['data'];
    } finally {
      release(reply.cast());
    }
  } finally {
    malloc.free(pointer);
  }
}

class ItmonitorError implements Exception {
  const ItmonitorError(this.message);
  final String message;
  @override
  String toString() => message;
}

class ItmonitorClient {
  const ItmonitorClient(
    this.directory, {
    this.origin = '',
    this.password = '',
    this.mode = 'demo',
  });
  final String directory, origin, password, mode;
  bool get local => origin.isEmpty;

  bool get onPhone => local && mode == 'phone';

  Future<dynamic> call(
    String op, {
    String? day,
    String? sport,
    Map<String, dynamic>? body,
  }) {
    final args = <String, dynamic>{
      'directory': directory,
      'op': op,
      'mode': mode,
      'origin': origin,
      'password': password,
      if (day != null) 'day': day,
      if (sport != null) 'sport': sport,
      if (body != null) 'body': body,
    };
    return Isolate.run(() => nativeCall(args));
  }
}
