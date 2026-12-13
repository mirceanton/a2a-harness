import { expect, it, vi } from "vitest";
import { NO_VOICE } from "./api";
import type { Capture } from "./audio";
import { VoiceSession } from "./session";

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

function setup(readAloud = true) {
  const clip = deferred<Blob | null>();
  const capture: Capture = {
    context: {} as AudioContext,
    stream: Promise.resolve({} as MediaStream),
    close: vi.fn(),
  };
  const finish = vi.fn(() => clip.resolve(new Blob(["audio"])));
  const record = vi.fn(() => ({ finish, result: clip.promise }));
  const deps = {
    openRecorder: vi.fn(async () => record),
    voicePreferences: vi.fn(async () => ({
      language: "ro",
      voice: "af_heart",
      readAloud,
    })),
    transcribe: vi.fn(async () => "Salut"),
    playSpeech: vi.fn(async () => {}),
  };
  const update = vi.fn();
  const session = new VoiceSession(update, deps);
  const caps = { ...NO_VOICE, transcription: true, speech: true };
  return { capture, finish, record, deps, update, session, clip, caps };
}

it("dictates exactly once and only inserts the transcript", async () => {
  const { capture, finish, record, deps, update, session, caps } = setup();
  const insert = vi.fn();
  const run = session.start({ kind: "dictation", capture, caps, insert });
  await vi.waitFor(() => expect(update).toHaveBeenLastCalledWith("recording"));
  session.finishRecording();
  await run;
  expect(finish).toHaveBeenCalledOnce();
  expect(record).toHaveBeenCalledWith(caps, false);
  expect(deps.transcribe).toHaveBeenCalledWith(
    expect.any(Blob),
    "ro",
    expect.any(AbortSignal),
  );
  expect(insert).toHaveBeenCalledWith("Salut");
  expect(deps.playSpeech).not.toHaveBeenCalled();
  expect(capture.close).toHaveBeenCalled();
});

it("voice mode waits for playback before listening again and discards a late recording on Stop", async () => {
  const { capture, record, deps, update, session, clip, caps } = setup();
  const second = deferred<Blob | null>();
  const playback = deferred<void>();
  record
    .mockImplementationOnce(() => ({ finish: vi.fn(), result: clip.promise }))
    .mockImplementationOnce(() => ({
      finish: vi.fn(),
      result: second.promise,
    }));
  deps.playSpeech.mockReturnValueOnce(playback.promise);
  const send = vi.fn(async () => "Hello!");
  const run = session.start({ kind: "voice", capture, caps, send });
  clip.resolve(new Blob(["audio"]));
  await vi.waitFor(() => expect(update).toHaveBeenLastCalledWith("speaking"));
  expect(send).toHaveBeenCalledWith("Salut", expect.any(AbortSignal));
  expect(deps.playSpeech).toHaveBeenCalledWith(
    capture.context,
    "Hello!",
    "af_heart",
    expect.any(AbortSignal),
  );
  expect(record).toHaveBeenCalledTimes(1);
  playback.resolve();
  await vi.waitFor(() => expect(record).toHaveBeenCalledTimes(2));
  expect(update.mock.calls.map(([phase]) => phase)).toEqual([
    "opening",
    "listening",
    "transcribing",
    "waiting",
    "speaking",
    "listening",
  ]);
  session.stop();
  second.resolve(new Blob(["audio"]));
  await run;
  expect(send).toHaveBeenCalledOnce();
  expect(update).toHaveBeenLastCalledWith("idle");
  expect(capture.close).toHaveBeenCalled();
});

it("honors the read-aloud preference and stops after no speech", async () => {
  const { capture, record, deps, update, session, clip, caps } = setup(false);
  record
    .mockImplementationOnce(() => ({ finish: vi.fn(), result: clip.promise }))
    .mockImplementationOnce(() => ({
      finish: vi.fn(),
      result: Promise.resolve(null),
    }));
  const send = vi.fn(async () => "Hello!");
  const run = session.start({ kind: "voice", capture, caps, send });
  clip.resolve(new Blob(["audio"]));
  await run;
  expect(send).toHaveBeenCalledOnce();
  expect(deps.playSpeech).not.toHaveBeenCalled();
  expect(update).toHaveBeenLastCalledWith(
    "idle",
    expect.stringContaining("No speech"),
  );
});

it("passes the original tap's capture to the new chat", async () => {
  const { capture, session, clip, caps } = setup();
  const create = vi.fn(async () => "new-chat");
  const open = vi.fn(async () => {});
  const run = session.start({
    kind: "new-chat",
    capture,
    caps,
    create,
    open,
  });
  expect(create).not.toHaveBeenCalled();
  clip.resolve(new Blob(["audio"]));
  await run;
  expect(open).toHaveBeenCalledWith("new-chat", capture, "Salut");
  expect(capture.close).not.toHaveBeenCalled();
});
