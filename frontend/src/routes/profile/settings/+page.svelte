<!--
  Profile Settings tab (mockups/screenshots/ProfileSettings.png).
  Appearance, Chat and voice, Notifications with channel cards, event×channel
  matrix and quiet hours. Data from ProfileService.GetSettings/UpdateSettings/
  TestNotification.

  Backend validation: theme=dark|light|system (default dark);
  density=comfortable|compact; interface font=system|humanist|serif|mono;
  UI scale=90|100|110|125 (percent); accent is #RRGGBB; voices and dictation
  languages come from the deployment's speech configuration; default model
  must be in the allowlist (get it from listModels); quiet hours are HH:MM
  with an IANA zone; UpdateSettings is full replace — always send every field.
-->
<script lang="ts">
  import { onDestroy, onMount } from "svelte";
  import { clients } from "#lib/api/clients.ts";
  import { create } from "@bufbuild/protobuf";
  import {
    type Settings,
    SettingsSchema,
    ChannelSettingsSchema,
    NotificationRouteSchema,
    QuietHoursSchema,
    NotificationChannel,
    NotificationEvent,
  } from "#lib/gen/harness/v1/profile_pb.ts";
  import type { Model } from "#lib/gen/harness/v1/agent_pb.ts";
  import { ConnectError, Code } from "@connectrpc/connect";
  import { IOS_PUSH_HINT, isIOS, isStandalone } from "#lib/pwa/install.ts";

  import { NO_VOICE, voiceCapabilities } from "#lib/voice/api.ts";
  import { playFromGesture } from "#lib/voice/playback.ts";
  import {
    ACCENTS,
    accentKey,
    applyAppearance,
    FONTS,
    UI_SCALES,
  } from "#lib/theme/appearance.ts";
  const LANG_LABELS: Record<string, string> = {
    ar: "العربية",
    bg: "Български",
    ca: "Català",
    cs: "Čeština",
    da: "Dansk",
    de: "Deutsch",
    el: "Ελληνικά",
    en: "English",
    es: "Español",
    et: "Eesti",
    fi: "Suomi",
    fr: "Français",
    he: "עברית",
    hi: "हिन्दी",
    hr: "Hrvatski",
    hu: "Magyar",
    id: "Indonesia",
    it: "Italiano",
    ja: "日本語",
    ko: "한국어",
    lt: "Lietuvių",
    lv: "Latviešu",
    nl: "Nederlands",
    no: "Norsk",
    pl: "Polski",
    pt: "Português",
    ro: "Română",
    ru: "Русский",
    sk: "Slovenčina",
    sl: "Slovenščina",
    sr: "Српски",
    sv: "Svenska",
    tr: "Türkçe",
    uk: "Українська",
    vi: "Tiếng Việt",
    zh: "中文",
  };
  // Accent color dots come from the shared appearance presets (Copper default).

  const CHANNELS: NotificationChannel[] = [
    NotificationChannel.NTFY,
    NotificationChannel.PUSHOVER,
    NotificationChannel.EMAIL,
    NotificationChannel.WEB_PUSH,
  ];
  const EVENTS: NotificationEvent[] = [
    NotificationEvent.APPROVAL_NEEDED,
    NotificationEvent.RUN_FAILED,
    NotificationEvent.RUN_FINISHED,
    NotificationEvent.PR_MERGED,
    NotificationEvent.WEEKLY_USAGE,
  ];
  const CHANNEL_LABELS: Record<number, string> = {
    [NotificationChannel.NTFY]: "ntfy",
    [NotificationChannel.PUSHOVER]: "Pushover",
    [NotificationChannel.EMAIL]: "Email",
    [NotificationChannel.WEB_PUSH]: "Web Push",
  };
  const EVENT_LABELS: Record<number, string> = {
    [NotificationEvent.APPROVAL_NEEDED]: "Approval needed",
    [NotificationEvent.RUN_FAILED]: "Run failed",
    [NotificationEvent.RUN_FINISHED]: "Run finished",
    [NotificationEvent.PR_MERGED]: "Team or agent PR merged",
    [NotificationEvent.WEEKLY_USAGE]: "Weekly usage summary",
  };
  let s: Settings = $state(create(SettingsSchema, { theme: "dark" }));
  let loading = $state(true);
  let error = $state("");
  let saved = $state(false);
  let saveError = $state("");
  let saveBusy = $state(false);
  let saveSeq = $state(0);
  let testResult: Record<number, string> = $state({});
  let testBusy: Record<number, boolean> = $state({});
  let models: Model[] = $state([]);
  let audio = $state(NO_VOICE);
  let availableChannels: NotificationChannel[] = $state([]);
  let vapidPublicKey = $state("");
  let pushRegistration: ServiceWorkerRegistration | undefined = $state();
  let pushSubscription: PushSubscription | null = $state(null);
  let pushRegistered = $state(false);
  let pushSupported = $state(false);
  let pushNeedsInstall = $state(false);
  let pushBusy = $state(false);
  let pushStatus = $state("");

  async function load() {
    error = "";
    loading = true;
    try {
      const [res, modelList, capabilities, voice] = await Promise.all([
        clients.profile.getSettings({}),
        clients.agent.listModels({ pageSize: 50 }),
        clients.profile.getNotificationCapabilities({}).catch(() => undefined),
        voiceCapabilities(),
      ]);
      if (res.settings) {
        s = res.settings;
        applyAppearance(s);
      }
      models = modelList.models;
      audio = voice;
      availableChannels = capabilities?.availableChannels ?? [];
      vapidPublicKey = capabilities?.vapidPublicKey ?? "";
    } catch (e) {
      error = String(e);
    } finally {
      loading = false;
    }
  }

  /** Save: always sends the whole Settings (full replace).
   *  Uses a sequence counter so an older response never overwrites newer
   *  local state (latest-wins). */
  async function save() {
    const mySeq = ++saveSeq;
    saveBusy = true;
    saveError = "";
    saved = false;
    try {
      const res = await clients.profile.updateSettings({ settings: s });
      // Only apply if no newer save has started.
      if (mySeq === saveSeq) {
        if (res.settings) {
          s = res.settings;
          applyAppearance(s);
        }
        saved = true;
      }
    } catch (e) {
      if (mySeq === saveSeq) {
        if (e instanceof ConnectError && e.code === Code.InvalidArgument) {
          saveError = e.message;
        } else {
          saveError = String(e);
        }
      }
    } finally {
      if (mySeq === saveSeq) {
        saveBusy = false;
      }
    }
  }

  // ---- Appearance helpers ----
  // Changes preview immediately; save() persists them (full replace).
  const activeAccent = $derived(accentKey(s.accentColor) || "copper");
  function setTheme(t: string) {
    s = create(SettingsSchema, { ...s, theme: t });
    applyAppearance(s);
    void save();
  }
  function setAccent(hex: string) {
    s = create(SettingsSchema, { ...s, accentColor: hex });
    applyAppearance(s);
    void save();
  }
  function setDensity(d: string) {
    s = create(SettingsSchema, { ...s, density: d });
    applyAppearance(s);
    void save();
  }
  function setFont(f: string) {
    s = create(SettingsSchema, { ...s, interfaceFont: f });
    applyAppearance(s);
    void save();
  }
  function setScale(scale: string) {
    s = create(SettingsSchema, { ...s, uiScale: scale });
    applyAppearance(s);
    void save();
  }

  // ---- Chat & voice helpers ----
  function setDefaultModel(m: string) {
    s = create(SettingsSchema, { ...s, defaultModelId: m });
    void save();
  }
  function setDictLang(l: string) {
    s = create(SettingsSchema, { ...s, dictationLanguage: l });
    void save();
  }
  function setVoice(v: string) {
    s = create(SettingsSchema, { ...s, voice: v });
    void save();
  }
  // A saved voice the server no longer offers falls back to the default (the server does the same on load).
  const effectiveVoice = $derived(
    audio.voices.includes(s.voice) ? s.voice : audio.defaultVoice,
  );
  const SAMPLE_PHRASE = "Hello, this is how I sound when I read your replies.";
  let sampling = $state<AbortController | undefined>();
  let sampleStatus = $state("");
  /** Tap-initiated: the audio context is unlocked synchronously inside this click. */
  async function playSample() {
    if (sampling) {
      sampling.abort();
      return;
    }
    const current = new AbortController();
    sampling = current;
    sampleStatus = "Preparing sample…";
    try {
      await playFromGesture(
        SAMPLE_PHRASE,
        effectiveVoice,
        current.signal,
        () => {
          sampleStatus = "Playing sample…";
        },
      );
      sampleStatus = "";
    } catch (e) {
      sampleStatus = current.signal.aborted
        ? ""
        : e instanceof Error
          ? e.message
          : "Couldn't play the sample.";
    } finally {
      if (sampling === current) sampling = undefined;
    }
  }
  onDestroy(() => sampling?.abort());
  function setReadAloud(v: boolean) {
    s = create(SettingsSchema, { ...s, readAloud: v });
    void save();
  }

  // ---- Notification helpers ----
  function findChannel(ch: NotificationChannel) {
    return s.channels.find((c) => c.channel === ch);
  }

  function chEnabled(ch: NotificationChannel): boolean {
    return findChannel(ch)?.enabled ?? false;
  }
  function chDestination(ch: NotificationChannel): string {
    return findChannel(ch)?.destination ?? "";
  }
  function chConnected(ch: NotificationChannel): boolean {
    return findChannel(ch)?.connected ?? false;
  }

  function upsertChannel(
    ch: NotificationChannel,
    patch: {
      enabled?: boolean;
      destination?: string;
      pushoverToken?: string;
      clearPushoverKey?: boolean;
    },
  ) {
    const existing = findChannel(ch);
    const updated = existing
      ? create(ChannelSettingsSchema, { ...existing, ...patch })
      : create(ChannelSettingsSchema, { channel: ch, ...patch });
    const channels = s.channels.map((c) => (c.channel === ch ? updated : c));
    if (!existing) channels.push(updated);
    s = create(SettingsSchema, { ...s, channels });
    void save();
  }

  function toggleRoute(event: NotificationEvent, channel: NotificationChannel) {
    const existing = s.notificationRoutes.find((r) => r.event === event);
    const channelsArr = existing?.channels ?? [];
    const has = channelsArr.includes(channel);
    const updated = create(NotificationRouteSchema, {
      event,
      channels: has
        ? channelsArr.filter((c) => c !== channel)
        : [...channelsArr, channel],
    });
    const routes = s.notificationRoutes
      .filter((r) => r.event !== event)
      .concat(updated.channels.length ? [updated] : []);
    // Ensure all events are present (even empty = off).
    for (const ev of EVENTS) {
      if (!routes.some((r) => r.event === ev)) {
        routes.push(
          create(NotificationRouteSchema, { event: ev, channels: [] }),
        );
      }
    }
    s = create(SettingsSchema, { ...s, notificationRoutes: routes });
    void save();
  }

  function toggleQuietHours() {
    const current = s.quietHours;
    const updated = create(QuietHoursSchema, {
      enabled: !current?.enabled,
      start: current?.start || "23:00",
      end: current?.end || "07:00",
      timeZone:
        current?.timeZone || Intl.DateTimeFormat().resolvedOptions().timeZone,
    });
    s = create(SettingsSchema, { ...s, quietHours: updated });
    void save();
  }

  async function testChannel(ch: NotificationChannel) {
    testBusy = { ...testBusy, [ch]: true };
    const prev = testResult;
    try {
      const res = await clients.profile.testNotification({ channel: ch });
      testResult = {
        ...prev,
        [ch]: res.sent ? "Sent" : res.message || "Failed",
      };
    } catch (e) {
      testResult = {
        ...prev,
        [ch]: String(e instanceof ConnectError ? e.message : e),
      };
    } finally {
      testBusy = { ...testBusy, [ch]: false };
    }
  }

  async function loadPushDevice() {
    pushNeedsInstall = isIOS() && !isStandalone();
    pushSupported =
      !pushNeedsInstall &&
      "Notification" in window &&
      "serviceWorker" in navigator &&
      "PushManager" in window;
    if (!pushSupported || !import.meta.env.PROD) return;
    try {
      pushRegistration = await navigator.serviceWorker.ready;
      pushSubscription = await pushRegistration.pushManager.getSubscription();
      if (pushSubscription) {
        const status = await clients.profile.getNotificationCapabilities({
          pushEndpoint: pushSubscription.endpoint,
        });
        pushRegistered = status.pushDeviceRegistered;
      }
    } catch {
      pushStatus = "Could not check this device’s subscription.";
    }
  }

  async function subscribePush() {
    if (!pushRegistration || !vapidPublicKey) return;
    pushBusy = true;
    pushStatus = "";
    try {
      // Start the permission request directly from the user’s click.
      if ((await Notification.requestPermission()) !== "granted") {
        pushStatus = "Allow notifications in your browser to subscribe.";
        return;
      }
      // Replace a stale subscription, including one left by a different account
      // or bound to a previous VAPID key.
      if (pushSubscription) await removePushSubscription();
      pushSubscription = await pushRegistration.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: vapidPublicKey,
      });
      const { endpoint, keys } = pushSubscription.toJSON();
      if (!endpoint || !keys?.p256dh || !keys.auth) throw new Error();
      await clients.profile.registerPushDevice({
        endpoint,
        p256dh: keys.p256dh,
        auth: keys.auth,
        vapidPublicKey,
      });
      pushRegistered = true;
    } catch {
      pushStatus = "Could not subscribe this device. Try again.";
    } finally {
      pushBusy = false;
    }
  }

  async function removePushSubscription() {
    if (!pushSubscription) return;
    await clients.profile.removePushDevice({
      endpoint: pushSubscription.endpoint,
    });
    pushRegistered = false;
    await pushSubscription.unsubscribe();
    pushSubscription = null;
  }

  async function unsubscribePush() {
    pushBusy = true;
    pushStatus = "";
    try {
      await removePushSubscription();
    } catch {
      pushStatus = "Could not unsubscribe this device. Try again.";
    } finally {
      pushBusy = false;
    }
  }

  function routeChecked(
    event: NotificationEvent,
    channel: NotificationChannel,
  ): boolean {
    const route = s.notificationRoutes.find((r) => r.event === event);
    return route?.channels.includes(channel) ?? false;
  }

  onMount(() => {
    void load();
    void loadPushDevice();
  });
</script>

<svelte:head><title>Settings</title></svelte:head>

<div class="tab-body">
  {#if error}
    <p class="error" role="alert">{error}</p>
  {:else if loading}
    <p class="muted">Loading settings…</p>
  {:else}
    <!-- Appearance -->
    <section>
      <h3 class="sec">Appearance</h3>
      <div class="row">
        <div><div class="label">Theme</div></div>
        <div class="pill-group" role="group" aria-label="Theme">
          {#each ["system", "dark", "light"] as theme (theme)}
            <button
              type="button"
              class="pill"
              class:pill-on={s.theme === theme}
              aria-pressed={s.theme === theme}
              onclick={() => setTheme(theme)}
            >
              {theme.charAt(0).toUpperCase() + theme.slice(1)}
            </button>
          {/each}
        </div>
      </div>
      <div class="row">
        <div><div class="label">Accent color</div></div>
        <div class="accent-dots">
          {#each ACCENTS as c (c.key)}
            <button
              type="button"
              aria-label="{c.name} accent"
              aria-pressed={activeAccent === c.key}
              class="adot"
              class:adot-on={activeAccent === c.key}
              style="background: {c.hex}"
              onclick={() => setAccent(c.hex)}
            ></button>
          {/each}
        </div>
      </div>
      <div class="row">
        <div><div class="label">Density</div></div>
        <div class="pill-group" role="group" aria-label="Density">
          {#each ["comfortable", "compact"] as d (d)}
            <button
              type="button"
              class="pill"
              class:pill-on={s.density === d}
              aria-pressed={s.density === d}
              onclick={() => setDensity(d)}
            >
              {d.charAt(0).toUpperCase() + d.slice(1)}
            </button>
          {/each}
        </div>
      </div>
      <div class="row">
        <div><div class="label">Interface font</div></div>
        <div class="pill-group" role="group" aria-label="Interface font">
          {#each FONTS as f (f.key)}
            <button
              type="button"
              class="pill"
              class:pill-on={(s.interfaceFont || "system") === f.key}
              aria-pressed={(s.interfaceFont || "system") === f.key}
              onclick={() => setFont(f.key)}
            >
              {f.name}
            </button>
          {/each}
        </div>
      </div>
      <div class="row">
        <div><div class="label">UI scale</div></div>
        <div class="pill-group" role="group" aria-label="UI scale">
          {#each UI_SCALES as scale (scale)}
            <button
              type="button"
              class="pill"
              class:pill-on={(s.uiScale || "100") === scale}
              aria-pressed={(s.uiScale || "100") === scale}
              onclick={() => setScale(scale)}
            >
              {scale}%
            </button>
          {/each}
        </div>
      </div>
    </section>

    <!-- Chat and voice -->
    <section>
      <h3 class="sec">Chat and voice</h3>
      <div class="row">
        <div><div class="label">Default model</div></div>
        <select
          aria-label="Default model"
          class="sel"
          value={s.defaultModelId}
          onchange={(e) => setDefaultModel(e.currentTarget.value)}
        >
          <option value="">Pick a model</option>
          {#each models as m (m.id)}
            <option value={m.id}>{m.displayName}</option>
          {/each}
        </select>
      </div>
      <div class="row">
        <div>
          <div class="label">Dictation language</div>
          <div class="hint">
            {audio.transcription
              ? "Speech to text runs through AgentGateway"
              : audio.transcriptionReason || "Dictation is not configured"}
          </div>
        </div>
        <select
          aria-label="Dictation language"
          class="sel"
          value={audio.transcription ? s.dictationLanguage : ""}
          disabled={!audio.transcription}
          onchange={(e) => setDictLang(e.currentTarget.value)}
        >
          <option value="">
            {audio.transcription ? "Auto-detect" : "Unavailable"}
          </option>
          {#each audio.languages as code (code)}
            <option value={code}>{LANG_LABELS[code] ?? code}</option>
          {/each}
        </select>
      </div>
      <div class="row">
        <div>
          <div class="label">Voice</div>
          {#if !audio.speech}<div class="hint">
              {audio.speechReason || "Read aloud is not configured"}
            </div>{/if}
        </div>
        <div class="voice-pick">
          <select
            aria-label="Voice"
            class="sel"
            value={audio.speech ? effectiveVoice : ""}
            disabled={!audio.speech}
            onchange={(e) => setVoice(e.currentTarget.value)}
          >
            {#if !audio.speech}<option value="">Unavailable</option>{/if}
            {#each audio.voices as v (v)}
              <option value={v}>{v}</option>
            {/each}
          </select>
          <button
            type="button"
            class="test-btn"
            disabled={!audio.speech}
            aria-label="Play a sample of the selected voice"
            onclick={playSample}
          >
            {sampling ? "Stop" : "Sample"}
          </button>
        </div>
      </div>
      {#if sampleStatus}<div class="hint" role="status">
          {sampleStatus}
        </div>{/if}
      <label class="row clickable">
        <span>
          <span class="label block">Read replies aloud in voice mode</span>
        </span>
        <span class="toggle" class:toggle-on={s.readAloud}>
          <input
            type="checkbox"
            role="switch"
            checked={s.readAloud}
            disabled={!audio.speech}
            onchange={(e) => setReadAloud(e.currentTarget.checked)}
          />
          <span class="toggle-knob" aria-hidden="true"></span>
        </span>
      </label>
    </section>

    <!-- Notifications -->
    <section class="notif-section">
      <h3 class="sec">Notifications</h3>
      {#if saveError}<p class="error" role="alert">{saveError}</p>{/if}
      {#if saveBusy}<p class="saved">Saving…</p>{/if}
      {#if saved}<p class="saved" role="status">Saved</p>{/if}

      <div class="channel-grid">
        {#each CHANNELS as ch (ch)}
          {@const enabled = chEnabled(ch)}
          {@const available = availableChannels.includes(ch)}
          <div class="ch-card">
            <div class="ch-header">
              <span class="ch-name">{CHANNEL_LABELS[ch]}</span>
              <label class="mini-toggle" class:mini-on={enabled}>
                <input
                  type="checkbox"
                  role="switch"
                  aria-label="Enable {CHANNEL_LABELS[ch]}"
                  checked={enabled}
                  disabled={!available || saveBusy}
                  onchange={(e) =>
                    upsertChannel(ch, {
                      enabled: e.currentTarget.checked,
                    })}
                />
                <span class="mini-knob" aria-hidden="true"></span>
              </label>
              {#if !available}
                <span class="ch-status ch-status-off">Unavailable</span>
              {:else if ch === NotificationChannel.WEB_PUSH}
                <span class="ch-status ch-status-muted">
                  {pushRegistered
                    ? "This device subscribed"
                    : "This device not subscribed"}
                </span>
              {:else if chConnected(ch)}
                <span class="ch-status ch-status-ok">● Connected</span>
              {:else if enabled && chDestination(ch)}
                <span class="ch-status ch-status-off">Not verified</span>
              {:else}
                <span class="ch-status ch-status-muted">Not configured</span>
              {/if}
            </div>

            {#if ch === NotificationChannel.EMAIL}
              <label for="ch-dest-{ch}" class="ch-hint">
                Email address override
              </label>
              <input
                id="ch-dest-{ch}"
                class="inp"
                type="email"
                value={chDestination(ch)}
                disabled={!available}
                placeholder="Use sign-in email"
                onblur={(e) => {
                  if (e.currentTarget.value !== chDestination(ch))
                    upsertChannel(ch, { destination: e.currentTarget.value });
                }}
              />
            {:else if ch === NotificationChannel.WEB_PUSH}
              {#if available && pushNeedsInstall}
                <span class="hint">{IOS_PUSH_HINT}</span>
              {:else if available && !pushSupported}
                <span class="hint">
                  This browser does not support Web Push.
                </span>
              {:else if pushSubscription}
                <button
                  type="button"
                  class="test-btn"
                  disabled={pushBusy}
                  onclick={unsubscribePush}
                >
                  Unsubscribe this device
                </button>
              {/if}
              {#if available && pushSupported && !pushRegistered}
                <button
                  type="button"
                  class="test-btn"
                  disabled={!pushRegistration || pushBusy}
                  onclick={subscribePush}
                >
                  Subscribe this device
                </button>
              {/if}
              {#if pushStatus}<span class="ch-result" role="status">
                  {pushStatus}
                </span>{/if}
            {:else}
              {#if ch === NotificationChannel.PUSHOVER}
                <label for="ch-token-{ch}" class="ch-hint">
                  Application token
                </label>
                <div class="hint">
                  Create your own application at pushover.net/apps/build; both
                  values are stored write-only and never shown again.
                </div>
                <input
                  id="ch-token-{ch}"
                  class="inp mono"
                  type="password"
                  autocomplete="new-password"
                  disabled={!available}
                  placeholder={findChannel(ch)?.hasPushoverToken
                    ? "Token saved"
                    : "Enter application token"}
                  value={findChannel(ch)?.pushoverToken ?? ""}
                  onblur={(e) => {
                    const pushoverToken = e.currentTarget.value;
                    if (
                      pushoverToken !== (findChannel(ch)?.pushoverToken ?? "")
                    )
                      upsertChannel(ch, { pushoverToken });
                  }}
                />
              {/if}
              <label for="ch-dest-{ch}" class="ch-hint">
                {ch === NotificationChannel.NTFY ? "Topic name" : "User key"}
              </label>
              {#if ch === NotificationChannel.NTFY}
                <div class="hint">
                  Topic on your ntfy server (e.g. harness-alerts)
                </div>
              {/if}
              <input
                id="ch-dest-{ch}"
                class="inp {ch === NotificationChannel.NTFY ? '' : 'mono'}"
                type={ch === NotificationChannel.PUSHOVER ? "password" : "text"}
                autocomplete={ch === NotificationChannel.PUSHOVER
                  ? "new-password"
                  : "off"}
                disabled={!available}
                placeholder={ch === NotificationChannel.NTFY
                  ? "harness-alerts"
                  : findChannel(ch)?.hasPushoverKey
                    ? "Key saved"
                    : "Enter user key"}
                value={chDestination(ch)}
                onblur={(e) => {
                  const destination = e.currentTarget.value;
                  if (destination !== chDestination(ch))
                    upsertChannel(ch, { destination });
                }}
              />
              {#if ch === NotificationChannel.PUSHOVER && (findChannel(ch)?.hasPushoverKey || findChannel(ch)?.hasPushoverToken)}
                <button
                  type="button"
                  class="test-btn"
                  disabled={!available || saveBusy}
                  onclick={() =>
                    upsertChannel(ch, {
                      destination: "",
                      pushoverToken: "",
                      clearPushoverKey: true,
                    })}
                >
                  Remove saved credentials
                </button>
              {/if}
            {/if}

            <button
              type="button"
              class="test-btn"
              disabled={testBusy[ch] || saveBusy || !enabled || !available}
              onclick={() => testChannel(ch)}
            >
              {testBusy[ch] ? "Sending…" : "Send test"}
            </button>
            {#if testResult[ch]}
              <span class="ch-result">{testResult[ch]}</span>
            {/if}
          </div>
        {/each}
      </div>

      {#if availableChannels.some((c) => chEnabled(c))}
        {@const matrixCols = CHANNELS.filter(
          (c) => chEnabled(c) && availableChannels.includes(c),
        )}
        {#if matrixCols.length}
          <div class="table-wrap">
            <table class="t">
              <thead>
                <tr>
                  <th scope="col">Notify me when</th>
                  {#each matrixCols as ch (ch)}
                    <th scope="col" class="tc">{CHANNEL_LABELS[ch]}</th>
                  {/each}
                </tr>
              </thead>
              <tbody>
                {#each EVENTS as ev (ev)}
                  <tr>
                    <th scope="row">{EVENT_LABELS[ev]}</th>
                    {#each matrixCols as ch (ch)}
                      <td class="tc">
                        <label class="hit">
                          <input
                            type="checkbox"
                            aria-label="{EVENT_LABELS[ev]} via {CHANNEL_LABELS[
                              ch
                            ]}"
                            checked={routeChecked(ev, ch)}
                            onchange={() => toggleRoute(ev, ch)}
                          />
                        </label>
                      </td>
                    {/each}
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      {/if}

      <label class="row clickable">
        <span>
          <span class="label block">
            Quiet hours, {s.quietHours?.start ?? "23:00"} to {s.quietHours
              ?.end ?? "07:00"}
          </span>
          <span class="hint">Only approvals and failures get through</span>
        </span>
        <span class="toggle" class:toggle-on={s.quietHours?.enabled}>
          <input
            type="checkbox"
            role="switch"
            checked={s.quietHours?.enabled ?? false}
            onchange={toggleQuietHours}
          />
          <span class="toggle-knob" aria-hidden="true"></span>
        </span>
      </label>
    </section>
  {/if}
</div>

<style>
  .tab-body {
    padding: 22px 24px 26px;
    display: flex;
    flex-direction: column;
    gap: 22px;
  }
  .sec {
    margin: 0 0 4px;
    font-size: var(--text-xs);
    font-weight: 600;
    color: var(--color-text-muted);
    text-transform: uppercase;
    letter-spacing: 0.06em;
  }
  section {
    display: flex;
    flex-direction: column;
  }
  .row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    padding: 12px 0;
    border-bottom: 1px solid var(--color-surface-active);
    flex-wrap: wrap;
  }
  .voice-pick {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .row.clickable {
    cursor: pointer;
  }
  .label {
    font-size: var(--text-base);
  }
  .label.block {
    display: block;
  }
  .hint {
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
    margin-top: 2px;
    display: block;
  }
  .sel {
    background: var(--color-bg);
    color: var(--color-text);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    height: 36px;
    padding: 0 10px;
    font: var(--text-sm) var(--font-sans);
  }

  .pill-group {
    display: inline-flex;
    gap: 2px;
    padding: 3px;
    background: var(--color-bg);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-md);
  }
  .pill {
    height: 34px;
    padding: 0 14px;
    border: 0;
    border-radius: var(--radius-xs);
    font: 500 var(--text-sm) var(--font-sans);
    background: transparent;
    color: var(--color-text-nav);
    cursor: pointer;
  }
  .pill-on {
    background: var(--color-surface-strong);
    color: var(--color-text);
  }

  .accent-dots {
    display: flex;
    gap: 10px;
  }
  .adot {
    width: 28px;
    height: 28px;
    border-radius: 50%;
    border: 0;
    cursor: pointer;
  }
  .adot-on {
    box-shadow:
      0 0 0 2px var(--color-surface-raised),
      0 0 0 4px currentColor;
  }

  .toggle {
    width: 36px;
    height: 20px;
    border-radius: 10px;
    background: var(--color-surface-strong);
    position: relative;
    flex-shrink: 0;
    display: inline-block;
    cursor: pointer;
  }
  .toggle-on {
    background: var(--color-accent);
  }
  .toggle input {
    position: absolute;
    opacity: 0;
    width: 1px;
    height: 1px;
  }
  .toggle-knob {
    position: absolute;
    top: 2px;
    left: 2px;
    width: 16px;
    height: 16px;
    border-radius: 50%;
    background: var(--color-on-accent);
    transition: left 0.15s;
  }
  .toggle-on .toggle-knob {
    left: 18px;
  }

  .notif-section {
    gap: 12px;
    display: flex;
    flex-direction: column;
  }
  .channel-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
    gap: 12px;
  }
  .ch-card {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
    padding: 14px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .ch-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .ch-name {
    font-weight: 600;
    font-size: var(--text-base);
  }
  .ch-status {
    font-size: var(--text-xs);
  }
  .ch-status-ok {
    color: var(--color-success);
  }
  .ch-status-off {
    color: var(--color-text-muted);
  }
  .ch-status-muted {
    color: var(--color-text-subtle);
  }
  .ch-hint {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
  }
  .inp {
    background: var(--color-bg);
    color: var(--color-text);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    height: 34px;
    padding: 0 10px;
    font-size: var(--text-xs);
    min-width: 0;
  }
  .inp.mono {
    font-family: var(--font-mono);
  }
  .test-btn {
    align-self: flex-start;
    background: transparent;
    color: var(--color-text);
    border: 1px solid var(--color-border-hover);
    border-radius: var(--radius-sm);
    padding: 0 12px;
    min-height: 32px;
    font: 500 var(--text-xs) var(--font-sans);
    cursor: pointer;
  }
  .test-btn:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .ch-result {
    font-size: var(--text-xs);
    color: var(--color-accent);
  }

  .table-wrap {
    overflow-x: auto;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
  }
  .t {
    border-collapse: separate;
    border-spacing: 0;
    overflow: clip;
    width: 100%;
    min-width: 480px;
    font-size: var(--text-sm);
  }
  .t th,
  .t td {
    padding: 12px 16px;
    border-bottom: 1px solid var(--color-border);
    text-align: left;
    font-weight: 400;
    color: var(--color-text-secondary);
  }
  .t thead th {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
    font-weight: 500;
    background: var(--color-surface);
  }
  .t tbody th {
    color: var(--color-text);
    font-weight: 500;
  }
  .t tbody tr:last-child th,
  .t tbody tr:last-child td {
    border-bottom: 0;
  }
  .tc {
    text-align: center;
  }
  .t input[type="checkbox"] {
    accent-color: var(--color-accent);
    width: 16px;
    height: 16px;
    margin: 0;
  }

  .error {
    color: var(--color-danger);
    margin: 0;
  }
  .saved {
    color: var(--color-success);
    margin: 0;
  }
  .muted {
    color: var(--color-text-muted);
    margin: 0;
  }
  .mini-toggle {
    width: 34px;
    height: 18px;
    border-radius: 9px;
    background: var(--color-surface-strong);
    position: relative;
    flex-shrink: 0;
    display: inline-block;
    cursor: pointer;
  }
  .mini-on {
    background: var(--color-accent);
  }
  .mini-toggle input {
    position: absolute;
    opacity: 0;
    width: 1px;
    height: 1px;
  }
  .mini-knob {
    position: absolute;
    top: 2px;
    left: 2px;
    width: 14px;
    height: 14px;
    border-radius: 50%;
    background: var(--color-on-accent);
    transition: left 0.15s;
  }
  .mini-on .mini-knob {
    left: 18px;
  }
  @media (max-width: 700px) {
    .tab-body {
      padding: 16px;
    }
  }
  /* Touch layouts: 44px tap targets. The switch tracks keep their look; the padding is the hit
     area (background-clip keeps it transparent). */
  @media (max-width: 1023.98px), (pointer: coarse) {
    .toggle,
    .mini-toggle {
      box-sizing: content-box;
      background-clip: content-box;
    }
    .toggle {
      padding: 12px 4px;
    }
    .toggle-knob {
      top: 14px;
      left: 6px;
    }
    .toggle-on .toggle-knob {
      left: 22px;
    }
    .mini-toggle {
      padding: 13px 5px;
    }
    .mini-knob {
      top: 15px;
      left: 7px;
    }
    .mini-on .mini-knob {
      left: 23px;
    }
    .hit {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      width: var(--tap-target);
      height: var(--tap-target);
    }
    .adot {
      /* 28px swatch drawn inside a 44px button. */
      box-sizing: content-box;
      width: 28px;
      height: 28px;
      padding: 8px;
      background-clip: content-box;
      background-origin: content-box;
    }
    .test-btn {
      min-height: var(--tap-target);
    }
  }
</style>
