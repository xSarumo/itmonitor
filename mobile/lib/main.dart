import 'dart:async';
import 'dart:convert';
import 'dart:math';
import 'dart:io';

import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:path_provider/path_provider.dart';
import 'package:url_launcher/url_launcher.dart';

import 'bridge.dart';

const blue = Color(0xff2448bb);
const navy = Color(0xff15254d);
const red = Color(0xffad293f);
const lightRed = Color(0xffffb9c1);
const storage = FlutterSecureStorage();
const widgetBridge = MethodChannel('ru.itmonitor.app/widget');

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  runApp(
    MaterialApp(
      title: 'itmonitor',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(
          seedColor: blue,
          primary: blue,
          secondary: red,
        ),
        scaffoldBackgroundColor: const Color(0xfff3f5fa),
        useMaterial3: true,
        inputDecorationTheme: const InputDecorationTheme(
          border: OutlineInputBorder(),
        ),
      ),
      home: const ItmonitorScreen(),
    ),
  );
}

class ItmonitorScreen extends StatefulWidget {
  const ItmonitorScreen({super.key});
  @override
  State<ItmonitorScreen> createState() => _ItmonitorScreenState();
}

class _ItmonitorScreenState extends State<ItmonitorScreen> with WidgetsBindingObserver {
  ItmonitorClient? api;
  Map<String, dynamic>? snapshot;
  Map<String, dynamic>? state;
  List<Map<String, dynamic>> lessons = const [];
  List<Map<String, dynamic>> sports = const [];
  String day = '', failure = '', lessonError = '', focus = '';
  String sport = 'all', sportsError = '';
  int page = 0;
  bool busy = false, polling = false, loadingLessons = false, pushOn = false;
  int revision = 0;
  Timer? timer;
  FirebaseMessaging? messaging;
  bool pushStarting = false;
  String? widgetToken, widgetPayload, device;
  final subscriptions = <StreamSubscription<dynamic>>[];

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    unawaited(start());
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    timer?.cancel();
    for (final sub in subscriptions) {
      unawaited(sub.cancel());
    }
    super.dispose();
  }

  Future<void> start() async {
    try {
      final directory = (await getApplicationSupportDirectory()).path;
      final saved = await storage.read(key: 'server');
      final data = saved == null
          ? <String, dynamic>{}
          : jsonDecode(saved) as Map<String, dynamic>;
      device = await storage.read(key: 'device');
      if (device == null) {
        final random = Random.secure();
        device = List.generate(
          16,
          (_) => random.nextInt(256).toRadixString(16).padLeft(2, '0'),
        ).join();
        await storage.write(key: 'device', value: device);
      }
      pushOn = await storage.read(key: 'push') == '1';
      api = ItmonitorClient(
        directory,
        origin: data['origin'] ?? '',
        password: data['password'] ?? '',
        mode:
            data['mode'] ??
            ((Platform.isIOS || Platform.isAndroid) ? 'phone' : 'demo'),
      );
      await refresh();
      if (mounted) {
        timer = Timer.periodic(const Duration(seconds: 3), (_) {
          unawaited(refresh());
        });
        unawaited(startPush());
      }
    } catch (e) {
      if (mounted) setState(() => failure = '$e');
    }
  }

  Future<void> startPush() async {
    if (messaging != null || pushStarting) return;
    pushStarting = true;
    try {
      if (Firebase.apps.isEmpty) await Firebase.initializeApp();
      final channel = FirebaseMessaging.instance;
      await channel.setForegroundNotificationPresentationOptions(
        alert: true,
        badge: true,
        sound: true,
      );
      messaging = channel;
      subscriptions.add(
        FirebaseMessaging.onMessageOpenedApp.listen(openNotice),
      );
      subscriptions.add(
        FirebaseMessaging.onMessage.listen((message) {
          if (!mounted) return;
          final title = message.notification?.title;
          if (title != null) {
            ScaffoldMessenger.of(context).showSnackBar(
              SnackBar(
                content: Text(title),
                action: SnackBarAction(
                  label: 'Открыть',
                  onPressed: () => openNotice(message),
                ),
              ),
            );
          }
          unawaited(refresh());
        }),
      );
      subscriptions.add(
        channel.onTokenRefresh.listen((token) {
          final client = api;
          if (pushOn && client != null && !client.local) {
            unawaited(
              client
                  .call(
                    'push-register',
                    body: {'device': device, 'token': token},
                  )
                  .catchError((Object _) => null),
            );
          }
        }),
      );
      final initial = await channel.getInitialMessage();
      if (initial != null) openNotice(initial);
      if (pushOn) await registerPush(request: false);
    } catch (_) {
      // Firebase configuration is optional for the local demo.
    } finally {
      pushStarting = false;
    }
  }

  void openNotice(RemoteMessage message) {
    if (!mounted) return;
    setState(() {
      focus = message.data['id'] as String? ?? '';
      page = 1;
    });
    unawaited(refresh());
  }

  Future<void> registerPush({required bool request}) async {
    final client = api;
    if (client == null || client.local || state?['pushAvailable'] != true) {
      throw const ItmonitorError('На сервере нужна настройка Firebase');
    }
    if (messaging == null) await startPush();
    final channel = messaging;
    if (channel == null) {
      throw const ItmonitorError('Этой сборке нужна конфигурация Firebase');
    }
    final permission = request
        ? await channel.requestPermission()
        : await channel.getNotificationSettings();
    if (permission.authorizationStatus != AuthorizationStatus.authorized &&
        permission.authorizationStatus != AuthorizationStatus.provisional) {
      throw const ItmonitorError(
        'Разрешите уведомления itmonitor в настройках телефона',
      );
    }
    if (Platform.isIOS && await channel.getAPNSToken() == null) {
      throw const ItmonitorError(
        'Телефон ещё не получил токен APNs. Попробуйте снова через несколько секунд',
      );
    }
    final token = await channel.getToken();
    if (token == null) {
      throw const ItmonitorError('Телефон ещё не получил push-токен');
    }
    await client.call(
      'push-register',
      body: {'device': device, 'token': token},
    );
    await storage.write(key: 'push', value: '1');
    if (mounted) setState(() => pushOn = true);
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState lifecycle) {
    if (lifecycle == AppLifecycleState.resumed) {
      timer?.cancel();
      timer = Timer.periodic(const Duration(seconds: 3), (_) {
        unawaited(refresh());
      });
      unawaited(refresh());
      if (pushOn) {
        unawaited(registerPush(request: false).catchError((Object _) {}));
      }
    } else {
      timer?.cancel();
    }
  }

  Future<void> refresh() async {
    final client = api;
    if (polling || client == null) return;
    polling = true;
    try {
      if (client.onPhone &&
          Platform.isIOS &&
          (snapshot?['count'] as int? ?? 0) > 0) {
        await client.call('phone-tick');
      }
      final next = await client.call('state') as Map<String, dynamic>;
      final widget = await client.call('widget') as Map<String, dynamic>;
      if (!mounted || api != client) return;
      final first = state == null || state?['needsToken'] == true;
      setState(() {
        state = next;
        snapshot = widget;
        failure = '';
        if (day.isEmpty) day = next['today'] as String;
      });
      if (first && next['needsToken'] != true) {
        if (next['demo'] != true) unawaited(loadSports());
        unawaited(loadDay(day));
      }
      await syncWidget(client, widget);
      if ((Platform.isAndroid || Platform.isIOS) &&
          WidgetsBinding.instance.lifecycleState == AppLifecycleState.resumed) {
        await widgetBridge.invokeMethod<void>('monitor', {
          if (client.onPhone && (widget['count'] as int? ?? 0) > 0)
            'directory': client.directory,
        });
      }
    } catch (e) {
      if (mounted && api == client) setState(() => failure = '$e');
    } finally {
      polling = false;
    }
  }

  Future<void> syncWidget(
    ItmonitorClient client,
    Map<String, dynamic> widget,
  ) async {
    try {
      if (!client.local && widgetToken == null) {
        final access =
            await client.call('widget-access') as Map<String, dynamic>;
        if (client != api) return;
        widgetToken = access['token'] as String?;
      }
      final data = jsonEncode(widget);
      if (data == widgetPayload) return;
      await widgetBridge.invokeMethod<void>('snapshot', {
        'json': data,
        'origin': client.origin,
        'token': widgetToken ?? '',
      });
      widgetPayload = data;
    } on MissingPluginException {
      /* The desktop smoke test has no home widget. */
    } on PlatformException {
      /* The app remains usable without a configured widget group. */
    }
  }

  Future<void> loadSports() async {
    final client = api;
    if (client == null) return;
    setState(() => sportsError = '');
    try {
      final types = await client.call('sports') as List;
      if (mounted && api == client) {
        final next = types.cast<Map<String, dynamic>>();
        final reset =
            sport != 'all' && !next.any((type) => '${type['id']}' == sport);
        setState(() {
          sports = next;
          if (reset) sport = 'all';
        });
        if (reset) await loadDay(day);
      }
    } catch (e) {
      if (mounted && api == client) setState(() => sportsError = '$e');
    }
  }

  Future<void> loadDay(String next, [String? nextSport]) async {
    final client = api;
    if (next.isEmpty || client == null || state?['needsToken'] == true) return;
    final rev = ++revision;
    setState(() {
      day = next;
      sport = nextSport ?? sport;
      loadingLessons = true;
      lessonError = '';
      lessons = const [];
    });
    try {
      final rows =
          await client.call('lessons', day: next, sport: sport) as List;
      if (mounted && rev == revision) {
        setState(() => lessons = rows.cast<Map<String, dynamic>>());
      }
    } catch (e) {
      if (mounted && rev == revision) setState(() => lessonError = '$e');
    } finally {
      if (mounted && rev == revision) setState(() => loadingLessons = false);
    }
  }

  Future<void> run(Future<void> Function() work) async {
    if (busy) return;
    setState(() => busy = true);
    try {
      await work();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('$e')));
      }
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<void> action(String op, Map<String, dynamic> data) => run(() async {
    final wasConnected = state?['needsToken'] == false;
    await api!.call(op, body: data);
    while (polling && mounted) {
      await Future<void>.delayed(const Duration(milliseconds: 50));
    }
    if (!mounted) return;
    await refresh();
    if (op == 'login' && wasConnected) {
      unawaited(loadSports());
      await loadDay(day);
    } else if (op == 'demo-open') {
      await loadDay(day);
    }
  });

  Future<void> subscribe(Map<String, dynamic> lesson) async {
    final client = api;
    final lessonDay = lesson['day'];
    final canAutoBook = state?['demo'] == false && lesson['signed'] != true;
    final prompt = canAutoBook
        ? 'Автозапись сработает, когда будет свободное место и ИТМО разрешит запись.'
        : 'Уведомить, когда появится место?';
    final auto = await showDialog<bool>(
      context: context,
      builder: (dialog) => AlertDialog(
        title: Text(lesson['name'] as String),
        content: Text(
          '$lessonDay · ${lesson['start']}–${lesson['end']}\n\n'
          '$prompt',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(dialog),
            child: const Text('Отмена'),
          ),
          OutlinedButton(
            onPressed: () => Navigator.pop(dialog, false),
            child: const Text('Только уведомить'),
          ),
          if (canAutoBook)
            FilledButton(
              onPressed: () => Navigator.pop(dialog, true),
              child: const Text('Записать автоматически'),
            ),
        ],
      ),
    );
    if (!mounted || api != client || auto == null) return;
    await action('subscribe', {
      'day': lessonDay,
      'lessonId': lesson['id'],
      'lessonName': lesson['name'],
      'lessonStart': lesson['start'],
      'sport': lesson['sportFilter'] ?? '',
      'auto': auto,
    });
  }

  Future<void> connect(String origin, String password, String mode) async {
    final current = api!;
    final candidate = ItmonitorClient(
      current.directory,
      origin: origin.trim(),
      password: password,
      mode: mode,
    );
    await candidate.call('state');
    if (current.origin != candidate.origin && pushOn && !current.local) {
      await current.call('push-remove', body: {'device': device});
      await storage.delete(key: 'push');
      pushOn = false;
    }
    await storage.write(
      key: 'server',
      value: jsonEncode({
        'origin': candidate.origin,
        'password': password,
        'mode': mode,
      }),
    );
    if (!mounted) return;
    setState(() {
      api = candidate;
      state = null;
      snapshot = null;
      day = '';
      sport = 'all';
      sports = const [];
      sportsError = '';
      lessons = const [];
      lessonError = '';
      loadingLessons = false;
      revision++;
      page = 0;
      widgetToken = null;
      widgetPayload = null;
    });
    while (polling && mounted) {
      await Future<void>.delayed(const Duration(milliseconds: 50));
    }
    if (mounted) await refresh();
  }

  @override
  Widget build(BuildContext context) {
    final ready = state != null && state?['needsToken'] != true;
    return Scaffold(
      appBar: AppBar(
        backgroundColor: Colors.white,
        title: Row(
          children: [
            Image.asset('assets/itmonitor-mark.png', width: 32, height: 32),
            const SizedBox(width: 9),
            const Text('itmonitor', style: TextStyle(fontWeight: FontWeight.w800)),
          ],
        ),
      ),
      bottomNavigationBar: NavigationBar(
        selectedIndex: page,
        onDestinationSelected: (i) => setState(() => page = i),
        destinations: const [
          NavigationDestination(
            icon: Icon(Icons.calendar_today_outlined),
            label: 'Расписание',
          ),
          NavigationDestination(
            icon: Icon(Icons.notifications_none),
            label: 'Подписки',
          ),
          NavigationDestination(icon: Icon(Icons.tune), label: 'Настройки'),
        ],
      ),
      body: SafeArea(
        child: Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 700),
            child: ListView(
              padding: const EdgeInsets.fromLTRB(18, 16, 18, 32),
              children: [
                if (failure.isNotEmpty)
                  Padding(
                    padding: const EdgeInsets.only(bottom: 10),
                    child: Text(
                      failure,
                      style: TextStyle(
                        color: Theme.of(context).colorScheme.error,
                      ),
                    ),
                  ),
                if (page == 2)
                  ...settings()
                else if (state == null) ...[
                  if (failure.isEmpty) const LinearProgressIndicator(),
                  if (failure.isNotEmpty)
                    FilledButton(
                      onPressed: api == null ? start : refresh,
                      child: const Text('Повторить'),
                    ),
                ] else if (!ready) ...[
                  const Text(
                    'Подключите ИТМО',
                    style: TextStyle(fontSize: 28, fontWeight: FontWeight.bold),
                  ),
                  const SizedBox(height: 12),
                  tokenForm(),
                ] else ...[
                  MonitorCard(data: snapshot ?? const {}),
                  const SizedBox(height: 22),
                  if (page == 0) ...schedule() else ...watches(),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget tokenForm() => SecretForm(
    label: 'Refresh-токен ИТМО',
    button: 'Сохранить токен',
    enabled: !busy,
    submit: (text) => action('login', {'refreshToken': text}),
  );

  List<Widget> settings() => [
    const Text(
      'Настройки',
      style: TextStyle(fontSize: 28, fontWeight: FontWeight.w800),
    ),
    const SizedBox(height: 14),
    if (api != null) ...[
      ListTile(
        contentPadding: EdgeInsets.zero,
        leading: const Icon(Icons.dns_outlined),
        title: Text(
          api!.onPhone
              ? 'На телефоне'
              : api!.local
              ? 'Деморежим'
              : api!.origin,
        ),
        subtitle: const Text('Выберите режим отслеживания'),
        onTap: busy ? null : editServer,
      ),
      OutlinedButton(
        onPressed: busy ? null : editServer,
        child: const Text('Выбрать режим'),
      ),
      if (!api!.local || api!.onPhone) ...[
        const SizedBox(height: 22),
        tokenForm(),
      ],
      if (!api!.local) ...[
        const SizedBox(height: 12),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          value: pushOn,
          title: const Text('Push-уведомления'),
          subtitle: const Text('Свободное место и вопрос о записи'),
          onChanged: busy
              ? null
              : (value) => run(() async {
                  if (value) {
                    await registerPush(request: true);
                  } else {
                    await api!.call('push-remove', body: {'device': device});
                    await storage.delete(key: 'push');
                    if (mounted) setState(() => pushOn = false);
                  }
                }),
        ),
      ],
    ],
    const Divider(),
    const ListTile(
      contentPadding: EdgeInsets.zero,
      leading: Icon(Icons.widgets_outlined),
      title: Text('Виджеты на главном экране'),
      subtitle: Text(
        'В меню виджетов выберите занятие, статус поиска или счётчик подписок.',
      ),
    ),
  ];

  Future<void> editServer() async {
    final origin = TextEditingController(text: api!.origin);
    final password = TextEditingController();
    final values = await showDialog<List<String>>(
      context: context,
      builder: (dialog) => AlertDialog(
        title: const Text('Сервер itmonitor'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              controller: origin,
              keyboardType: TextInputType.url,
              autocorrect: false,
              decoration: const InputDecoration(labelText: 'HTTPS-адрес'),
            ),
            const SizedBox(height: 10),
            TextField(
              controller: password,
              obscureText: true,
              autocorrect: false,
              decoration: const InputDecoration(labelText: 'WEB_PASSWORD'),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(dialog, ['', '', 'demo']),
            child: const Text('Деморежим'),
          ),
          if (Platform.isAndroid || Platform.isIOS)
            TextButton(
              onPressed: () => Navigator.pop(dialog, ['', '', 'phone']),
              child: const Text('На телефоне'),
            ),
          FilledButton(
            onPressed: () {
              if (origin.text.trim().isNotEmpty) {
                Navigator.pop(dialog, [origin.text, password.text, 'demo']);
              }
            },
            child: const Text('Подключить'),
          ),
        ],
      ),
    );
    Future<void>.delayed(const Duration(milliseconds: 350), () {
      origin.dispose();
      password.dispose();
    });
    if (values != null && mounted) {
      await run(() => connect(values[0], values[1], values[2]));
    }
  }

  List<Widget> schedule() {
    final ids = (state!['watches'] as List)
        .where((w) => w['lesson']['day'] == day)
        .map((w) => w['lesson']['id'])
        .toSet();
    return [
      Row(
        mainAxisAlignment: MainAxisAlignment.spaceBetween,
        children: [
          const Text(
            'Расписание',
            style: TextStyle(fontSize: 24, fontWeight: FontWeight.w800),
          ),
          TextButton.icon(
            icon: const Icon(Icons.calendar_today, size: 18),
            label: Text(day),
            onPressed: () async {
              final today = DateTime.parse(state!['today'] as String);
              final date = await showDatePicker(
                context: context,
                firstDate: today,
                lastDate: DateTime(today.year + 5),
                initialDate: DateTime.tryParse(day) ?? today,
              );
              if (date != null) {
                await loadDay(date.toIso8601String().substring(0, 10));
              }
            },
          ),
        ],
      ),
      Text(state!['building'] as String, style: const TextStyle(color: navy)),
      const SizedBox(height: 12),
      if (state?['demo'] == false) ...[
        InputDecorator(
          decoration: const InputDecoration(labelText: 'Вид спорта'),
          child: DropdownButtonHideUnderline(
            child: DropdownButton<String>(
              isExpanded: true,
              value: sport,
              items: [
                const DropdownMenuItem(
                  value: 'all',
                  child: Text('Все виды спорта'),
                ),
                for (final type in sports)
                  DropdownMenuItem(
                    value: '${type['id']}',
                    child: Text(
                      type['value'] as String,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
              ],
              onChanged: (value) {
                if (value != null && value != sport) {
                  unawaited(loadDay(day, value));
                }
              },
            ),
          ),
        ),
        if (sportsError.isNotEmpty)
          TextButton(
            onPressed: loadSports,
            child: Text('$sportsError · Повторить'),
          ),
        const SizedBox(height: 12),
      ],
      if (loadingLessons) const LinearProgressIndicator(),
      if (lessonError.isNotEmpty)
        TextButton(
          onPressed: () => loadDay(day),
          child: Text('$lessonError · Повторить'),
        ),
      if (!loadingLessons && lessonError.isEmpty && lessons.isEmpty)
        const Text('На этот день занятий нет.'),
      for (final lesson in lessons)
        Card(
          child: Padding(
            padding: const EdgeInsets.all(14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  '${lesson['start']}–${lesson['end']}  ·  ${lesson['room']}',
                  style: const TextStyle(color: blue),
                ),
                Text(
                  lesson['name'] as String,
                  style: const TextStyle(
                    fontSize: 19,
                    fontWeight: FontWeight.w700,
                  ),
                ),
                if (lesson['signed'] == true) const Text('Вы записаны'),
                Row(
                  mainAxisAlignment: MainAxisAlignment.spaceBetween,
                  children: [
                    Text(
                      lesson['available'] > 0
                          ? 'Мест: ${lesson['available']}'
                          : 'Мест нет',
                    ),
                    if (ids.contains(lesson['id']))
                      TextButton(
                        onPressed: () => setState(() => page = 1),
                        child: const Text('В подписках'),
                      )
                    else
                      OutlinedButton(
                        onPressed:
                            busy ||
                                DateTime.parse(
                                  lesson['begins'] as String,
                                ).isBefore(DateTime.now())
                            ? null
                            : () => subscribe(lesson),
                        child: const Text('Подписаться'),
                      ),
                  ],
                ),
              ],
            ),
          ),
        ),
    ];
  }

  List<Widget> watches() {
    final items = (state!['watches'] as List)
        .cast<Map<String, dynamic>>()
        .toList();
    if (focus.isNotEmpty) {
      final index = items.indexWhere((w) => w['id'] == focus);
      if (index > 0) items.insert(0, items.removeAt(index));
    }
    return [
      const Text(
        'Мои подписки',
        style: TextStyle(fontSize: 24, fontWeight: FontWeight.w800),
      ),
      if (items.isEmpty)
        const Padding(
          padding: EdgeInsets.only(top: 12),
          child: Text('Выберите занятие в расписании.'),
        ),
      for (final w in items)
        Card(
          child: Padding(
            padding: const EdgeInsets.all(14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        w['phase'] == 'watching' && w['auto'] == true
                            ? 'Ищем место · автозапись'
                            : phaseLabel(w['phase']),
                        style: const TextStyle(
                          color: blue,
                          fontWeight: FontWeight.w700,
                        ),
                      ),
                    ),
                    IconButton(
                      tooltip: 'Удалить подписку',
                      onPressed: busy
                          ? null
                          : () => action('remove', {'id': w['id']}),
                      icon: const Icon(Icons.delete_outline),
                    ),
                  ],
                ),
                Text(
                  w['lesson']['name'] as String,
                  style: const TextStyle(
                    fontSize: 19,
                    fontWeight: FontWeight.w700,
                  ),
                ),
                Text(
                  '${w['lesson']['day']} · ${w['lesson']['start']} · ${w['lesson']['room']}',
                ),
                if (w['phase'] == 'watching' && state!['demo'] == true)
                  TextButton(
                    onPressed: busy
                        ? null
                        : () => action('demo-open', {'id': w['id']}),
                    child: const Text('Открыть тестовое место'),
                  ),
                if (w['bookingError'] case final String error)
                  Text('Автозапись не подтверждена. $error'),
                if (w['phase'] == 'found' &&
                    w['auto'] == true &&
                    w['bookingError'] == null)
                  const Text(
                    'Автозапись включена. Проверяем, когда ИТМО разрешит запись.',
                  ),
                if (w['phase'] == 'found' ||
                    w['phase'] == 'asking' ||
                    w['phase'] == 'review')
                  TextButton(
                    onPressed: () => launchUrl(
                      Uri.https('my.itmo.ru'),
                      mode: LaunchMode.externalApplication,
                    ),
                    child: Text(
                      w['phase'] == 'review'
                          ? 'Открыть мой ИТМО'
                          : 'Записаться в мой ИТМО',
                    ),
                  ),
                if (w['phase'] == 'asking') ...[
                  const Text(
                    'Успел записаться?',
                    style: TextStyle(fontWeight: FontWeight.bold),
                  ),
                  Wrap(
                    spacing: 8,
                    children: [
                      FilledButton(
                        onPressed: busy
                            ? null
                            : () => action('answer', {
                                'id': w['id'],
                                'cycle': w['cycle'],
                                'yes': true,
                              }),
                        child: const Text('Да, успел'),
                      ),
                      OutlinedButton(
                        onPressed: busy
                            ? null
                            : () => action('answer', {
                                'id': w['id'],
                                'cycle': w['cycle'],
                                'yes': false,
                              }),
                        child: const Text('Продолжить поиск'),
                      ),
                    ],
                  ),
                ],
              ],
            ),
          ),
        ),
    ];
  }
}

String phaseLabel(dynamic phase) => switch (phase) {
  'watching' => 'Ищем место',
  'found' => 'Есть место',
  'asking' => 'Ждём ответа',
  'review' => 'Проверьте результат автозаписи',
  'done' => 'Запись подтверждена',
  'expired' => 'Занятие началось',
  'error' => 'Ошибка проверки',
  _ => 'Спорт ИТМО',
};

class MonitorCard extends StatelessWidget {
  const MonitorCard({super.key, required this.data});
  final Map<String, dynamic> data;
  @override
  Widget build(BuildContext context) {
    final checked = DateTime.tryParse(
      data['checked'] as String? ?? '',
    )?.toLocal();
    return Container(
      clipBehavior: Clip.antiAlias,
      decoration: BoxDecoration(
        borderRadius: BorderRadius.circular(24),
        gradient: const LinearGradient(colors: [navy, blue]),
      ),
      child: Stack(
        children: [
          Positioned(
            top: -57,
            right: -40,
            child: SizedBox(
              width: 250,
              height: 250,
              child: CustomPaint(painter: TrackPainter()),
            ),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(20, 20, 20, 18),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    const Icon(
                      Icons.radar,
                      color: lightRed,
                      size: 21,
                    ),
                    const SizedBox(width: 7),
                    Text(
                      phaseLabel(data['phase']).toUpperCase(),
                      style: const TextStyle(
                        color: lightRed,
                        fontWeight: FontWeight.w800,
                        letterSpacing: 1,
                      ),
                    ),
                    const Spacer(),
                    if (data['demo'] == true)
                      const Text(
                        'ДЕМО',
                        style: TextStyle(color: Colors.white70),
                      ),
                  ],
                ),
                const SizedBox(height: 15),
                Text(
                  data['title'] as String? ?? 'Нет активных подписок',
                  style: const TextStyle(
                    fontSize: 25,
                    color: Colors.white,
                    fontWeight: FontWeight.w800,
                  ),
                ),
                const SizedBox(height: 4),
                Text(
                  data['detail'] as String? ?? 'Выберите занятие',
                  style: const TextStyle(color: Colors.white70),
                ),
                const SizedBox(height: 16),
                Text(
                  '${data['count'] ?? 0} активных · ${checked == null ? 'проверок пока нет' : MaterialLocalizations.of(context).formatTimeOfDay(TimeOfDay.fromDateTime(checked), alwaysUse24HourFormat: true)}',
                  style: const TextStyle(fontSize: 12, color: Colors.white70),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class TrackPainter extends CustomPainter {
  @override
  void paint(Canvas canvas, Size size) {
    canvas.translate(size.width / 2, size.height / 2);
    canvas.rotate(-.6);
    for (var i = 0; i < 6; i++) {
      canvas.drawRRect(
        RRect.fromRectAndRadius(
          Rect.fromCenter(
            center: Offset.zero,
            width: 230 - i * 19,
            height: 140 - i * 16,
          ),
          const Radius.circular(65),
        ),
        Paint()
          ..color = (i == 3 ? lightRed : Colors.white).withValues(
            alpha: i == 3 ? 0.4 : 0.16,
          )
          ..style = PaintingStyle.stroke
          ..strokeWidth = 2,
      );
    }
  }

  @override
  bool shouldRepaint(covariant CustomPainter oldDelegate) => false;
}

class SecretForm extends StatefulWidget {
  const SecretForm({
    super.key,
    required this.label,
    required this.button,
    required this.enabled,
    required this.submit,
  });
  final String label, button;
  final bool enabled;
  final Future<void> Function(String) submit;
  @override
  State<SecretForm> createState() => _SecretFormState();
}

class _SecretFormState extends State<SecretForm> {
  final text = TextEditingController();
  @override
  void dispose() {
    text.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      TextField(
        controller: text,
        obscureText: true,
        autocorrect: false,
        enableSuggestions: false,
        decoration: InputDecoration(labelText: widget.label),
      ),
      const SizedBox(height: 10),
      FilledButton(
        onPressed: widget.enabled
            ? () {
                final token = text.text.trim();
                if (token.isNotEmpty) {
                  text.clear();
                  unawaited(widget.submit(token));
                }
              }
            : null,
        child: Text(widget.button),
      ),
    ],
  );
}
