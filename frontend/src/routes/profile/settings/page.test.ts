import { create } from "@bufbuild/protobuf";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clients } from "#lib/api/clients.ts";
import * as voice from "#lib/voice/api.ts";
import { ListModelsResponseSchema } from "#lib/gen/harness/v1/agent_pb.ts";
import {
  ChannelSettingsSchema,
  GetNotificationCapabilitiesResponseSchema,
  GetSettingsResponseSchema,
  NotificationChannel,
  NotificationEvent,
  NotificationRouteSchema,
  QuietHoursSchema,
  SettingsSchema,
  TestNotificationResponseSchema,
  UpdateSettingsResponseSchema,
} from "#lib/gen/harness/v1/profile_pb.ts";
import SettingsPage from "./+page.svelte";

const mockModels = create(ListModelsResponseSchema, {
  models: [
    {
      id: "sonnet-5.5",
      displayName: "Sonnet 5.5",
      route: "agentgateway / anthropic",
      description: "",
    },
    {
      id: "qwen3-32b",
      displayName: "Qwen3 32B",
      route: "agentgateway / vllm (local)",
      description: "",
    },
  ],
  nextPageToken: "",
});

const mockSettings = create(SettingsSchema, {
  theme: "dark",
  accentColor: "#5EEAD4",
  density: "comfortable",
  defaultModelId: "sonnet-5.5",
  dictationLanguage: "en",
  voice: "af_heart",
  readAloud: true,
  channels: [
    create(ChannelSettingsSchema, {
      channel: NotificationChannel.NTFY,
      enabled: true,
      destination: "https://ntfy.lab/harness-mircea",
      connected: true,
    }),
    create(ChannelSettingsSchema, {
      channel: NotificationChannel.PUSHOVER,
      enabled: true,
      hasPushoverKey: true,
      hasPushoverToken: true,
      connected: true,
    }),
    create(ChannelSettingsSchema, {
      channel: NotificationChannel.EMAIL,
      enabled: false,
      destination: "mircea@example.com",
      connected: false,
    }),
    create(ChannelSettingsSchema, {
      channel: NotificationChannel.WEB_PUSH,
      enabled: false,
      destination: "",
      connected: false,
    }),
  ],
  notificationRoutes: [
    create(NotificationRouteSchema, {
      event: NotificationEvent.APPROVAL_NEEDED,
      channels: [1, 2],
    }),
    create(NotificationRouteSchema, {
      event: NotificationEvent.RUN_FAILED,
      channels: [1, 3],
    }),
    create(NotificationRouteSchema, {
      event: NotificationEvent.RUN_FINISHED,
      channels: [],
    }),
    create(NotificationRouteSchema, {
      event: NotificationEvent.PR_MERGED,
      channels: [1, 3],
    }),
    create(NotificationRouteSchema, {
      event: NotificationEvent.WEEKLY_USAGE,
      channels: [3],
    }),
  ],
  quietHours: create(QuietHoursSchema, {
    enabled: true,
    start: "23:00",
    end: "07:00",
    timeZone: "Europe/Bucharest",
  }),
});

afterEach(() => vi.restoreAllMocks());

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}

function mockLoad(emailAvailable = false) {
  vi.spyOn(voice, "voiceCapabilities").mockResolvedValue({
    ...voice.NO_VOICE,
    transcription: true,
    speech: true,
    languages: ["en", "ro"],
    voices: ["af_heart", "af_bella"],
    defaultVoice: "af_heart",
  });
  vi.spyOn(clients.agent, "listModels").mockResolvedValue(mockModels);
  vi.spyOn(clients.profile, "getSettings").mockResolvedValue(
    create(GetSettingsResponseSchema, { settings: mockSettings }),
  );
  vi.spyOn(clients.profile, "getNotificationCapabilities").mockResolvedValue(
    create(GetNotificationCapabilitiesResponseSchema, {
      availableChannels: [
        NotificationChannel.NTFY,
        NotificationChannel.PUSHOVER,
        ...(emailAvailable ? [NotificationChannel.EMAIL] : []),
      ],
    }),
  );
}

describe("Settings voice while discovery has not produced anything", () => {
  afterEach(() => vi.restoreAllMocks());

  it("disables the voice controls with the server's reason", async () => {
    mockLoad();
    vi.spyOn(voice, "voiceCapabilities").mockResolvedValue({
      ...voice.NO_VOICE,
      transcriptionReason:
        "Speech is unavailable right now (the speech service could not be reached).",
      speechReason:
        "Speech is unavailable right now (the speech service could not be reached).",
    });
    render(SettingsPage);
    await waitFor(() =>
      expect(screen.getByText("Chat and voice")).toBeTruthy(),
    );
    expect(screen.getAllByText(/Speech is unavailable right now/)).toHaveLength(
      2,
    );
    expect(
      screen.getByRole<HTMLButtonElement>("button", { name: "Voice" }).disabled,
    ).toBe(true);
    expect(
      screen.getByRole<HTMLButtonElement>("button", {
        name: "Play a sample of the selected voice",
      }).disabled,
    ).toBe(true);
  });

  it("offers discovered voices and falls back to the default for an unknown saved voice", async () => {
    mockLoad();
    vi.spyOn(voice, "voiceCapabilities").mockResolvedValue({
      ...voice.NO_VOICE,
      transcription: true,
      speech: true,
      voices: ["bf_emma", "af_heart"],
      defaultVoice: "af_heart",
    });
    vi.spyOn(clients.profile, "getSettings").mockResolvedValue(
      create(GetSettingsResponseSchema, {
        settings: { ...mockSettings, voice: "alloy" },
      }),
    );
    render(SettingsPage);
    await waitFor(() =>
      expect(screen.getByText("Chat and voice")).toBeTruthy(),
    );
    const trigger = screen.getByRole("button", { name: "Voice" });
    expect(trigger.textContent).toContain("af_heart");
    await fireEvent.click(trigger);
    expect(optionLabels()).toEqual(["bf_emma", "af_heart"]);
  });
});

const optionLabels = () =>
  screen.getAllByRole("option").map((o) => o.textContent?.trim());

describe("Settings tab", () => {
  it("renders appearance section with Theme, Accent color, and Density", async () => {
    mockLoad();
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Appearance")).toBeTruthy());
    expect(screen.getByText("Accent color")).toBeTruthy();
    expect(screen.getByRole("group", { name: "Theme" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "Density" })).toBeTruthy();
  });

  it("renders Chat and voice section with model picker", async () => {
    mockLoad();
    render(SettingsPage);
    await waitFor(() =>
      expect(screen.getByText("Chat and voice")).toBeTruthy(),
    );
    const model = screen.getByRole("button", { name: "Default model" });
    expect(model.textContent).toContain("Sonnet 5.5");
    await fireEvent.click(model);
    expect(optionLabels()).toEqual(["Sonnet 5.5", "Qwen3 32B"]);
    await fireEvent.click(model);
    const languages = screen.getByRole("button", {
      name: "Dictation language",
    });
    await fireEvent.click(languages);
    expect(optionLabels()).toHaveLength(3);
    await fireEvent.click(languages);
    const voices = screen.getByRole("button", { name: "Voice" });
    expect(voices.textContent).toContain("af_heart");
    await fireEvent.click(voices);
    expect(optionLabels()).toEqual(["af_heart", "af_bella"]);
  });

  it("shows the placeholder when the saved default model is not listed", async () => {
    mockLoad();
    vi.spyOn(clients.profile, "getSettings").mockResolvedValue(
      create(GetSettingsResponseSchema, {
        settings: { ...mockSettings, defaultModelId: "retired-model" },
      }),
    );
    render(SettingsPage);
    await waitFor(() =>
      expect(screen.getByText("Chat and voice")).toBeTruthy(),
    );
    expect(
      screen.getByRole("button", { name: "Default model" }).textContent,
    ).toContain("Pick a model");
  });

  it("renders notification channel cards with all four channels", async () => {
    mockLoad();
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Notifications")).toBeTruthy());
    // ntfy and Pushover appear both in card name and matrix header
    const ntfyEls = screen.getAllByText("ntfy");
    expect(ntfyEls.length).toBe(2);
    const pushEls = screen.getAllByText("Pushover");
    expect(pushEls.length).toBe(2);
    expect(screen.getByText("Email")).toBeTruthy();
    expect(screen.getByText("Web Push")).toBeTruthy();
  });

  it("shows unavailable channels and hides the stored Pushover key", async () => {
    mockLoad();
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Notifications")).toBeTruthy());
    expect(screen.getAllByText("Unavailable")).toHaveLength(2);
    expect((screen.getByLabelText("User key") as HTMLInputElement).value).toBe(
      "",
    );
    expect(screen.getByPlaceholderText("Key saved")).toBeTruthy();
    expect(
      (screen.getByLabelText("Application token") as HTMLInputElement).value,
    ).toBe("");
    expect(screen.getByPlaceholderText("Token saved")).toBeTruthy();
  });

  it("saves the Pushover application token and user key as separate write-only fields", async () => {
    mockLoad();
    const update = vi
      .spyOn(clients.profile, "updateSettings")
      .mockResolvedValue(
        create(UpdateSettingsResponseSchema, { settings: mockSettings }),
      );
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Notifications")).toBeTruthy());
    const token = screen.getByLabelText("Application token");
    await fireEvent.input(token, { target: { value: "t".repeat(30) } });
    await fireEvent.blur(token);
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    const sent = update.mock.calls[0]?.[0]?.settings?.channels?.find(
      (c) => c.channel === NotificationChannel.PUSHOVER,
    );
    expect(sent?.pushoverToken).toBe("t".repeat(30));
    expect(sent?.destination).toBe("");
    // The saved value is not echoed back into the field.
    await waitFor(() =>
      expect(
        (screen.getByLabelText("Application token") as HTMLInputElement).value,
      ).toBe(""),
    );
  });

  it("removes both saved Pushover credentials", async () => {
    mockLoad();
    const update = vi
      .spyOn(clients.profile, "updateSettings")
      .mockResolvedValue(
        create(UpdateSettingsResponseSchema, { settings: mockSettings }),
      );
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Notifications")).toBeTruthy());
    await fireEvent.click(
      screen.getByRole("button", { name: "Remove saved credentials" }),
    );
    await waitFor(() => expect(update).toHaveBeenCalled());
    const sent = update.mock.calls[0]?.[0]?.settings?.channels?.find(
      (c) => c.channel === NotificationChannel.PUSHOVER,
    );
    expect(sent?.clearPushoverKey).toBe(true);
    expect(sent?.pushoverToken).toBe("");
  });

  it("shows the event×channel matrix for enabled channels", async () => {
    mockLoad();
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Notifications")).toBeTruthy());
    // Matrix columns for enabled and configured channels.
    expect(screen.getByRole("columnheader", { name: "ntfy" })).toBeTruthy();
    expect(screen.getByRole("columnheader", { name: "Pushover" })).toBeTruthy();
  });

  it("shows quiet hours toggle", async () => {
    mockLoad();
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText(/Quiet hours/)).toBeTruthy());
  });

  it("calls updateSettings when theme is changed", async () => {
    mockLoad();
    const update = vi
      .spyOn(clients.profile, "updateSettings")
      .mockResolvedValue(
        create(UpdateSettingsResponseSchema, { settings: mockSettings }),
      );
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Appearance")).toBeTruthy());
    await fireEvent.click(screen.getByRole("button", { name: "Light" }));
    await waitFor(() => expect(update).toHaveBeenCalled());
  });

  it("sends a test notification", async () => {
    mockLoad();
    vi.spyOn(clients.profile, "updateSettings").mockResolvedValue(
      create(UpdateSettingsResponseSchema, { settings: mockSettings }),
    );
    const testSpy = vi
      .spyOn(clients.profile, "testNotification")
      .mockResolvedValue(
        create(TestNotificationResponseSchema, {
          sent: true,
          message: "Delivered",
        }),
      );
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Notifications")).toBeTruthy());
    const sendButtons = screen.getAllByText("Send test");
    await fireEvent.click(sendButtons[0]);
    await waitFor(() =>
      expect(testSpy).toHaveBeenCalledWith({
        channel: NotificationChannel.NTFY,
      }),
    );
    expect(screen.getByText("Sent")).toBeTruthy();
  });

  it("shows loading message before data arrives", () => {
    vi.spyOn(clients.profile, "getSettings").mockReturnValue(
      new Promise(() => {}),
    );
    vi.spyOn(clients.agent, "listModels").mockReturnValue(
      new Promise(() => {}),
    );
    render(SettingsPage);
    expect(screen.getByText("Loading settings…")).toBeTruthy();
  });

  it("shows an error message on load failure", async () => {
    vi.spyOn(clients.profile, "getSettings").mockRejectedValue(
      new Error("timeout"),
    );
    vi.spyOn(clients.agent, "listModels").mockResolvedValue(mockModels);
    render(SettingsPage);
    await waitFor(() =>
      expect(screen.getByRole("alert")).toHaveProperty(
        "textContent",
        "Error: timeout",
      ),
    );
  });

  it("toggles a channel from disabled to enabled", async () => {
    mockLoad(true);
    const emailEnabled = create(SettingsSchema, {
      ...mockSettings,
      channels: mockSettings.channels.map((c) =>
        c.channel === NotificationChannel.EMAIL
          ? create(ChannelSettingsSchema, { ...c, enabled: true })
          : c,
      ),
    });
    vi.spyOn(clients.profile, "updateSettings").mockResolvedValue(
      create(UpdateSettingsResponseSchema, { settings: emailEnabled }),
    );
    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Notifications")).toBeTruthy());

    // Email starts disabled; find its toggle and enable it.
    const toggles = screen.getAllByRole("switch");
    const emailToggle = toggles.find(
      (t) => t.getAttribute("aria-label") === "Enable Email",
    ) as HTMLInputElement;
    expect(emailToggle).toBeTruthy();
    expect(emailToggle.checked).toBe(false);

    await fireEvent.click(emailToggle!);
    expect(emailToggle.checked).toBe(true);
  });

  it("ignores stale save responses (latest-wins)", async () => {
    mockLoad();

    // First save (click Light) will be slow; second save (click System)
    // resolves immediately. The stale Light response must NOT overwrite.
    const stale =
      deferred<
        ReturnType<typeof create<typeof UpdateSettingsResponseSchema>>
      >();

    const systemSettings = create(SettingsSchema, {
      ...mockSettings,
      theme: "system",
    });

    const updateSpy = vi.spyOn(clients.profile, "updateSettings");
    updateSpy.mockImplementationOnce(() => stale.promise);
    updateSpy.mockResolvedValue(
      create(UpdateSettingsResponseSchema, { settings: systemSettings }),
    );

    render(SettingsPage);
    await waitFor(() => expect(screen.getByText("Appearance")).toBeTruthy());

    // Click Light — triggers slow save (seq 1).
    await fireEvent.click(screen.getByRole("button", { name: "Light" }));
    expect(updateSpy).toHaveBeenCalledTimes(1);

    // Click System — triggers fast save (seq 2). Scoped to the Theme group:
    // the interface font picker also has a "System" pill.
    const themeGroup = within(screen.getByRole("group", { name: "Theme" }));
    await fireEvent.click(themeGroup.getByRole("button", { name: "System" }));
    expect(updateSpy).toHaveBeenCalledTimes(2);

    // Wait for second save to settle.
    await waitFor(() => expect(screen.getByText("Saved")).toBeTruthy());

    // Now resolve the stale save (seq 1) with the OLD light theme.
    const lightSettings = create(SettingsSchema, {
      ...mockSettings,
      theme: "light",
    });
    stale.resolve(
      create(UpdateSettingsResponseSchema, { settings: lightSettings }),
    );
    // Let microtasks flush.
    await new Promise((r) => setTimeout(r, 0));

    // The stale response must have been discarded — System pill remains active.
    const systemPill = themeGroup.getByRole("button", { name: "System" });
    expect(systemPill.getAttribute("aria-pressed")).toBe("true");

    const lightPill = screen.getByRole("button", { name: "Light" });
    expect(lightPill.getAttribute("aria-pressed")).toBe("false");
  });
});
