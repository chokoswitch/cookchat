import assert from "node:assert/strict";

import { GeminiLiveSession } from "./GeminiLiveSession";
import { afterEach, beforeEach, describe, test } from "bun:test";

// Use the real browser SDK, replacing only the browser devices and signaling endpoint.
class FakeChannel {
  readyState = "connecting";
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  sent: {
    event_type: string;
    call_id?: string;
    name?: string;
    is_error?: boolean;
    result?: { output?: string; error?: string };
  }[] = [];
  send(data: string) {
    this.sent.push(JSON.parse(data));
  }
  emit(event: unknown) {
    this.onmessage?.({ data: JSON.stringify(event) });
  }
  close() {
    this.readyState = "closed";
  }
}

class FakePeer extends EventTarget {
  channel = new FakeChannel();
  closed = Promise.withResolvers<void>();
  localDescription?: { sdp: string };
  remoteDescription?: RTCSessionDescriptionInit;
  constructor() {
    super();
    peers.push(this);
  }
  addTrack(track: unknown) {
    assert.equal(track, mic);
  }
  createDataChannel(label: string) {
    assert.equal(label, "events");
    return this.channel;
  }
  async createOffer() {
    return { type: "offer", sdp: "browser offer" };
  }
  async setLocalDescription(offer: { sdp: string }) {
    this.localDescription = offer;
  }
  async setRemoteDescription(answer: RTCSessionDescriptionInit) {
    this.remoteDescription = answer;
    this.dispatchEvent(
      Object.assign(new Event("track"), { track: { kind: "audio" } }),
    );
    this.channel.readyState = "open";
    this.channel.onopen?.();
  }
  close() {
    this.closed.resolve();
  }
}

class FakeAudio {
  static latest: FakeAudio;
  srcObject: unknown;
  sinkId?: string;
  playing = false;
  constructor() {
    FakeAudio.latest = this;
  }
  async setSinkId(id: string) {
    this.sinkId = id;
  }
  async play() {
    this.playing = true;
  }
  pause() {
    this.playing = false;
  }
}

const globals = ["RTCPeerConnection", "navigator", "Audio", "fetch"] as const;
const saved = globals.map((key) =>
  Object.getOwnPropertyDescriptor(globalThis, key),
);
const tick = () => new Promise<void>((resolve) => setTimeout(resolve, 0));
const mic = {
  kind: "audio",
  stop: () => {
    stops++;
  },
};
const stream = { getTracks: () => [mic] } as unknown as MediaStream;
const token = "auth_tokens/test";
let peers: FakePeer[];
let requests: Request[];
let answerSdp: string;
let starts: number;
let stops: number;
let steps: number[];
let ingredients: number;
let speaking: boolean[];
let session: GeminiLiveSession;

beforeEach(() => {
  peers = [];
  requests = [];
  answerSdp = "Google answer";
  starts = 0;
  stops = 0;
  steps = [];
  ingredients = 0;
  speaking = [];
  const replacements = {
    RTCPeerConnection: FakePeer,
    Audio: FakeAudio,
    navigator: {
      mediaDevices: {
        getUserMedia: async ({ audio }: MediaStreamConstraints) => {
          assert.deepEqual((audio as MediaTrackConstraints).deviceId, {
            exact: "mic",
          });
          return stream;
        },
      },
    },
    fetch: async (input: RequestInfo, init?: RequestInit) => {
      requests.push(new Request(input, init));
      return Response.json({ answer_sdp: answerSdp });
    },
  };
  for (const key of globals) {
    Object.defineProperty(globalThis, key, {
      configurable: true,
      value: replacements[key],
    });
  }
  session = new GeminiLiveSession({
    createSession: async () => {
      starts++;
      return {
        sessionId: "int_1",
        chatApiKey: token,
        startMessage: "こんにちは！",
      };
    },
    microphoneDeviceId: "mic",
    speakerDeviceId: "speaker",
    navigateToStep: (index) => steps.push(index),
    navigateToIngredients: () => {
      ingredients++;
    },
    onSpeaking: (value) => speaking.push(value),
  });
});

afterEach(() => {
  session.stop();
  globals.forEach((key, i) => {
    const descriptor = saved[i];
    if (descriptor) Object.defineProperty(globalThis, key, descriptor);
    else Reflect.deleteProperty(globalThis, key);
  });
});

describe("GeminiLiveSession", () => {
  test("fills only missing ICE foundations in the Gemini answer", async () => {
    const ipv4 = "1 udp 2113932031 192.0.2.10 3478 typ host generation 0";
    const ipv6 =
      "1 tcp 2113939710 2001:db8::1 19305 typ host tcptype passive generation 0";
    const valid = "a=candidate:42 1 udp 2113932030 192.0.2.20 3478 typ host";
    answerSdp = [
      "v=0",
      "a=ice-lite",
      `a=candidate: ${ipv4}`,
      valid,
      `a=candidate: ${ipv6}`,
      "",
    ].join("\r\n");

    const running = session.run();
    await tick();
    assert.deepEqual(peers[0].remoteDescription, {
      type: "answer",
      sdp: [
        "v=0",
        "a=ice-lite",
        `a=candidate:gemini1 ${ipv4}`,
        valid,
        `a=candidate:gemini2 ${ipv6}`,
        "",
      ].join("\r\n"),
    });
    peers[0].channel.emit({ event_type: "interaction.completed" });
    await running;
  });

  test("negotiates with the scoped token, plays audio, and greets only once across reconnects", async () => {
    const running = session.run();
    await tick();
    const first = peers[0].channel;
    assert.deepEqual(peers[0].remoteDescription, {
      type: "answer",
      sdp: "Google answer",
    });
    assert.equal(FakeAudio.latest.sinkId, "speaker");
    assert.equal(FakeAudio.latest.playing, true);
    assert.deepEqual(first.sent, [
      {
        event_type: "input",
        content: [{ type: "text", text: "こんにちは！" }],
      },
    ]);
    first.emit({
      event_type: "interaction.status_update",
      status: "in_progress",
    });
    first.emit({ event_type: "output.interrupted" });
    first.emit({ event_type: "interaction.requires_reconnection" });
    await tick();
    assert.deepEqual(speaking, [true, false]);
    await peers[0].closed.promise;
    assert.equal(stops, 0);
    assert.equal(starts, 1);
    assert.equal(requests.length, 2);
    for (const req of requests) {
      assert.equal(req.method, "POST");
      assert.equal(
        req.url,
        "https://generativelanguage.googleapis.com/v1beta/interactions/int_1:webrtc",
      );
      assert.equal(req.headers.get("x-goog-api-key"), token);
      assert.deepEqual(await req.json(), { offer_sdp: "browser offer" });
    }
    const second = peers[1].channel;
    assert.deepEqual(second.sent, []);
    second.emit({ event_type: "output.audio.start" });
    second.emit({ event_type: "interaction.status_update", status: "idle" });
    second.emit({ event_type: "interaction.completed" });
    await running;
    assert.deepEqual(speaking, [true, false, true, false]);
    await peers[1].closed.promise;
    assert.equal(stops, 1);
    assert.equal(FakeAudio.latest.playing, false);
  });

  test("returns correlated tool results and rejects invalid navigation", async () => {
    const running = session.run();
    await tick();
    const channel = peers[0].channel;
    for (const [id, name, args] of [
      ["first", "navigate_to_step", { step: 4 }],
      ["second", "navigate_to_ingredients", {}],
      ["bad", "navigate_to_step", { step: 0 }],
    ]) {
      channel.emit({
        event_type: "function_call",
        call_id: id,
        name,
        arguments: args,
      });
    }
    await tick();
    assert.deepEqual(steps, [3]);
    assert.equal(ingredients, 1);
    assert.deepEqual(
      channel.sent
        .slice(1)
        .map((e) => [e.event_type, e.call_id, e.name, e.is_error]),
      [
        ["function_result", "first", "navigate_to_step", false],
        ["function_result", "second", "navigate_to_ingredients", false],
        ["function_result", "bad", "navigate_to_step", true],
      ],
    );
    assert.match(channel.sent[1].result?.output ?? "", /step 4/);
    assert.ok(channel.sent[3].result?.error);
    session.stop();
    session.stop();
    await running;
    assert.equal(channel.sent.at(-1)?.event_type, "interaction.cancel");
    assert.equal(stops, 1);
    await peers[0].closed.promise;
  });

  test("releases a late microphone without issuing credentials after stop", async () => {
    const permission = Promise.withResolvers<MediaStream>();
    navigator.mediaDevices.getUserMedia = () => permission.promise;
    const running = session.run();
    session.stop();
    permission.resolve(stream);
    await running;
    assert.equal(starts, 0);
    assert.equal(stops, 1);
  });

  test("cancels pending WebRTC signaling and stops the microphone", async () => {
    Object.defineProperty(globalThis, "fetch", {
      configurable: true,
      value: (_url: string, init: RequestInit) =>
        new Promise((_resolve, reject) => {
          init.signal?.addEventListener("abort", () =>
            reject(new Error("aborted")),
          );
        }),
    });
    const running = session.run();
    await tick();
    session.stop();
    await assert.rejects(running, /signaling/);
    assert.equal(stops, 1);
    await peers[0].closed.promise;
  });

  test("surfaces server errors and releases the microphone", async () => {
    const running = session.run();
    await tick();
    peers[0].channel.emit({
      event_type: "error",
      error: { message: "unavailable" },
    });
    await assert.rejects(running, /unavailable/);
    assert.equal(stops, 1);
    await peers[0].closed.promise;
  });
});
