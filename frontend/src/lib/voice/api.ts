import { clients } from "#lib/api/clients.ts";

export interface VoiceCapabilities {
  transcription: boolean;
  speech: boolean;
  languages: string[];
  voices: string[];
  defaultVoice: string;
  maxUploadBytes: number;
  maxRecordSeconds: number;
  /** Why a feature is off (e.g. the speech server is unreachable); empty when it is on. */
  transcriptionReason?: string;
  speechReason?: string;
}

export const NO_VOICE: VoiceCapabilities = {
  transcription: false,
  speech: false,
  languages: [],
  voices: [],
  defaultVoice: "",
  maxUploadBytes: 0,
  maxRecordSeconds: 0,
};

async function request(path: string, init?: RequestInit) {
  const res = await fetch(`/api/voice/${path}`, { cache: "no-store", ...init });
  if (!res.ok) {
    const body = await res.json().catch(() => undefined);
    throw new Error(
      body?.message ??
        (res.status === 401
          ? "Your session expired. Sign in again."
          : "The speech service is unavailable."),
    );
  }
  return res;
}

export async function voiceCapabilities(
  signal?: AbortSignal,
): Promise<VoiceCapabilities> {
  try {
    return await (await request("capabilities", { signal })).json();
  } catch {
    return NO_VOICE;
  }
}

export async function voicePreferences(
  caps: VoiceCapabilities,
  signal: AbortSignal,
) {
  const { settings } = await clients.profile.getSettings({}, { signal });
  const language = settings?.dictationLanguage ?? "";
  const voice = settings?.voice ?? "";
  return {
    language: caps.languages.includes(language) ? language : "",
    voice: caps.voices.includes(voice) ? voice : caps.defaultVoice,
    readAloud: caps.speech && !!settings?.readAloud,
  };
}

export async function transcribe(
  audio: Blob,
  language: string,
  signal: AbortSignal,
) {
  const query = language ? `?${new URLSearchParams({ language })}` : "";
  const res = await request(`transcriptions${query}`, {
    method: "POST",
    headers: { "Content-Type": audio.type },
    body: audio,
    signal,
  });
  const data: { text: string } = await res.json();
  return data.text.trim();
}

export async function speech(
  input: string,
  voice: string,
  signal: AbortSignal,
) {
  const res = await request("speech", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ input, voice }),
    signal,
  });
  return res.arrayBuffer();
}
