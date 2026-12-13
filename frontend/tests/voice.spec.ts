import { expect, test, type Page } from "@playwright/test";
import { Buffer } from "node:buffer";
import { mkdir, writeFile } from "node:fs/promises";
import { dirname } from "node:path";

const fakeMedia = [
  "--use-fake-device-for-media-stream",
  "--use-fake-ui-for-media-stream",
  "--autoplay-policy=user-gesture-required",
];
const phone = { viewport: { width: 390, height: 844 }, hasTouch: true };
test.use({
  ...phone,
  launchOptions: { args: fakeMedia },
});

function toneWav(rate = 8000, seconds = 1, toneSeconds = 1) {
  const payload = rate * 2 * seconds;
  const wav = Buffer.alloc(44 + payload);
  wav.write("RIFF");
  wav.writeUInt32LE(wav.length - 8, 4);
  wav.write("WAVEfmt ", 8);
  wav.writeUInt32LE(16, 16);
  wav.writeUInt16LE(1, 20);
  wav.writeUInt16LE(1, 22);
  wav.writeUInt32LE(rate, 24);
  wav.writeUInt32LE(rate * 2, 28);
  wav.writeUInt16LE(2, 32);
  wav.writeUInt16LE(16, 34);
  wav.write("data", 36);
  wav.writeUInt32LE(payload, 40);
  const toneFrames = Math.min(rate * toneSeconds, rate * seconds);
  for (let i = 0; i < toneFrames; i++)
    wav.writeInt16LE(
      10000 * Math.sin((i * 2 * Math.PI * 440) / rate),
      44 + i * 2,
    );
  return wav;
}

async function stubVoice(page: Page) {
  await page.addInitScript(() => {
    const gum = navigator.mediaDevices.getUserMedia.bind(
      navigator.mediaDevices,
    );
    navigator.mediaDevices.getUserMedia = (constraints) => {
      document.documentElement.dataset.gumAudio = JSON.stringify(
        constraints?.audio ?? null,
      );
      return gum(constraints);
    };
    const port = Object.getOwnPropertyDescriptor(
      AudioWorkletNode.prototype,
      "port",
    )!;
    Object.defineProperty(AudioWorkletNode.prototype, "port", {
      ...port,
      get() {
        const channel: MessagePort = port.get!.call(this);
        channel.addEventListener(
          "message",
          () => {
            document.documentElement.dataset.recordedAudio = "true";
          },
          { once: true },
        );
        return channel;
      },
    });
    const original = AudioBufferSourceNode.prototype.start;
    AudioBufferSourceNode.prototype.start = function (...args) {
      if (this.buffer && this.buffer.length > 1) {
        document.documentElement.dataset.playedReply = this.context.state;
      }
      return original.apply(this, args);
    };
  });
  await page.route("**/api/voice/capabilities", (route) =>
    route.fulfill({
      json: {
        transcription: true,
        speech: true,
        languages: ["en", "ro"],
        voices: ["af_heart"],
        defaultVoice: "af_heart",
        maxUploadBytes: 12 << 20,
        maxRecordSeconds: 60,
      },
    }),
  );
  await page.route("**/api/voice/transcriptions?*", async (route) => {
    const req = route.request();
    expect(req.method()).toBe("POST");
    expect(new URL(req.url()).searchParams.get("language")).toBe("en");
    expect(req.headers()["content-type"]).toBe("audio/wav");
    const audio = req.postDataBuffer()!;
    // Decode the canonical WAV layout the backend validates, field by field.
    expect(audio.toString("ascii", 0, 4)).toBe("RIFF");
    expect(audio.readUInt32LE(4)).toBe(audio.length - 8);
    expect(audio.toString("ascii", 8, 16)).toBe("WAVEfmt ");
    expect(audio.readUInt32LE(16)).toBe(16);
    expect(audio.readUInt16LE(20)).toBe(1); // PCM
    expect(audio.readUInt16LE(22)).toBe(1); // mono
    const rate = audio.readUInt32LE(24);
    expect(rate).toBeGreaterThanOrEqual(8_000);
    expect(rate).toBeLessThanOrEqual(96_000);
    expect(audio.readUInt32LE(28)).toBe(rate * 2); // byte rate
    expect(audio.readUInt16LE(32)).toBe(2); // block align
    expect(audio.readUInt16LE(34)).toBe(16); // bits per sample
    expect(audio.toString("ascii", 36, 40)).toBe("data");
    expect(audio.readUInt32LE(40)).toBe(audio.length - 44);
    expect(audio.length).toBeGreaterThan(44);
    // The upload must carry real signal: a silent microphone never reaches STT.
    let peak = 0;
    for (let i = 44; i + 1 < audio.length; i += 2)
      peak = Math.max(peak, Math.abs(audio.readInt16LE(i)));
    expect(peak).toBeGreaterThan(100);
    await route.fulfill({ json: { text: "dictated words" } });
  });
  const speech: { input: string; voice: string }[] = [];
  await page.route("**/api/voice/speech", async (route) => {
    speech.push(route.request().postDataJSON());
    await route.fulfill({ contentType: "audio/wav", body: toneWav() });
  });
  return speech;
}

test("fake microphone dictates at the caret and a tap plays the reply", async ({
  playwright,
  baseURL,
}, testInfo) => {
  test.setTimeout(60_000);
  // Feed a continuous tone so the short dictation window always carries signal;
  // the silence guard must not reject a healthy microphone.
  const file = testInfo.outputPath("mic.wav");
  await mkdir(dirname(file), { recursive: true });
  await writeFile(file, toneWav(48000, 6, 6));
  const browser = await playwright.chromium.launch({
    args: [...fakeMedia, `--use-file-for-fake-audio-capture=${file}`],
  });
  try {
    const page = await browser.newPage({ baseURL, ...phone });
    const speech = await stubVoice(page);
    await page.goto("/");
    const box = page.getByLabel("Message");
    await box.fill("Insert here");
    await box.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(6, 6));
    await page.getByRole("button", { name: "Dictate" }).tap();
    await expect(page.getByText("Recording dictation…")).toBeVisible({
      timeout: 20_000,
    });
    // Raw capture: browser audio processing stays off (it can mute real mics on macOS).
    await expect(page.locator("html")).toHaveAttribute(
      "data-gum-audio",
      JSON.stringify({
        channelCount: 1,
        echoCancellation: false,
        noiseSuppression: false,
        autoGainControl: false,
      }),
    );
    await expect(page.locator("html")).toHaveAttribute(
      "data-recorded-audio",
      "true",
    );
    await page.getByRole("button", { name: "Finish dictation" }).tap();
    await expect(box).toHaveValue("Insert dictated words here");
    await expect(page).toHaveURL("/");
    await page.getByRole("button", { name: "Send", exact: true }).tap();
    await expect(page).toHaveURL(/\/chat\/n\d+$/);
    await expect(
      page.getByRole("log").getByText(/This is a mocked reply/),
    ).toBeVisible();
    const read = page.getByRole("button", { name: "Read aloud", exact: true });
    await expect(read).toBeEnabled();
    expect(speech).toHaveLength(0);
    await expect(page.locator("html")).not.toHaveAttribute("data-played-reply");
    await read.tap();
    await expect(page.locator("html")).toHaveAttribute(
      "data-played-reply",
      "running",
    );
    expect(speech).toEqual([
      {
        input: expect.stringContaining("Insert dictated words here"),
        voice: "af_heart",
      },
    ]);
  } finally {
    await browser.close();
  }
});

test("a silent microphone reports guidance instead of uploading silence", async ({
  playwright,
  baseURL,
}, testInfo) => {
  test.setTimeout(60_000);
  // Digital silence, like the all-zero stream Chrome's processing chain can
  // deliver from a real microphone: it must never reach the speech service.
  const file = testInfo.outputPath("mic.wav");
  await mkdir(dirname(file), { recursive: true });
  await writeFile(file, toneWav(48000, 6, 0));
  const browser = await playwright.chromium.launch({
    args: [...fakeMedia, `--use-file-for-fake-audio-capture=${file}`],
  });
  try {
    const page = await browser.newPage({ baseURL, ...phone });
    await stubVoice(page);
    let uploads = 0;
    await page.route("**/api/voice/transcriptions?*", (route) => {
      uploads++;
      return route.fulfill({ json: { text: "silence was uploaded" } });
    });
    await page.goto("/");
    await page.getByRole("button", { name: "Dictate" }).tap();
    await expect(page.getByText("Recording dictation…")).toBeVisible({
      timeout: 20_000,
    });
    await expect(page.locator("html")).toHaveAttribute(
      "data-recorded-audio",
      "true",
    );
    await page.getByRole("button", { name: "Finish dictation" }).tap();
    await expect(page.locator(".voice-error")).toHaveText(
      "The microphone recorded silence. Check the input device and input volume in your system settings, then try again.",
    );
    expect(uploads).toBe(0);
  } finally {
    await browser.close();
  }
});

test("voice mode sends a first turn, reads the reply, and listens for the next turn", async ({
  playwright,
  baseURL,
}, testInfo) => {
  test.setTimeout(60_000);
  // Loop one second of tone followed by five seconds of quiet through the
  // real microphone and VAD path, including the handoff from the home screen.
  const file = testInfo.outputPath("mic.wav");
  await mkdir(dirname(file), { recursive: true });
  await writeFile(file, toneWav(48000, 6));
  const browser = await playwright.chromium.launch({
    args: [...fakeMedia, `--use-file-for-fake-audio-capture=${file}`],
  });
  try {
    const page = await browser.newPage({ baseURL, ...phone });
    const speech = await stubVoice(page);
    await page.goto("/");
    await page.getByRole("button", { name: "Voice mode" }).tap();
    await expect(page).toHaveURL(/\/chat\/n\d+$/, { timeout: 25_000 });
    await expect(
      page.getByRole("log").getByText("dictated words", { exact: true }),
    ).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute(
      "data-played-reply",
      "running",
      { timeout: 10_000 },
    );
    await expect(page.getByText("Listening…", { exact: true })).toBeVisible();
    expect(speech[0]).toEqual({
      input: expect.stringContaining("dictated words"),
      voice: "af_heart",
    });
    await page.getByRole("button", { name: "Stop voice" }).tap();
    await expect(page.getByText("Listening…", { exact: true })).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "Voice mode" }),
    ).toBeEnabled();
  } finally {
    await browser.close();
  }
});

test("Settings lists the server's voices and Sample plays the selected one on tap", async ({
  page,
}) => {
  const speech = await stubVoice(page);
  await page.route("**/api/voice/capabilities", (route) =>
    route.fulfill({
      json: {
        transcription: true,
        speech: true,
        languages: ["en"],
        voices: ["af_heart", "bf_emma"],
        defaultVoice: "af_heart",
        maxUploadBytes: 12 << 20,
        maxRecordSeconds: 60,
      },
    }),
  );
  await page.goto("/profile/settings");
  const voice = page.getByLabel("Voice", { exact: true });
  await expect(voice.locator("option")).toHaveText(["af_heart", "bf_emma"]);
  // The mock's saved voice is not in the server's list: the select falls back to the default.
  await expect(voice).toHaveValue("af_heart");
  await voice.selectOption("bf_emma");
  expect(speech).toHaveLength(0); // nothing plays until the tap
  await page
    .getByRole("button", { name: "Play a sample of the selected voice" })
    .click();
  await expect(page.locator("html")).toHaveAttribute(
    "data-played-reply",
    "running",
  );
  expect(speech).toEqual([
    { input: expect.stringContaining("how I sound"), voice: "bf_emma" },
  ]);
});
