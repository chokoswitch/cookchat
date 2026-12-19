import {
  GoogleGenAI,
  type InteractionWebRTCConnection,
  InteractionWebRTCTransport,
} from "@google/genai/web";

import {
  type ChatSession,
  invokeNavigationTool,
  type NavigationCallbacks,
} from "./types";

type GeminiSessionOptions = NavigationCallbacks & {
  createSession: (signal: AbortSignal) => Promise<{
    sessionId: string;
    chatApiKey: string;
    startMessage: string;
  }>;
  microphoneDeviceId?: string;
  speakerDeviceId?: string;
  onSpeaking: (speaking: boolean) => void;
};

function createGeminiPeer(configuration?: RTCConfiguration) {
  // Gemini can return "a=candidate: 1 udp ..." with an empty ICE foundation.
  // Firefox drops these candidates. Supply the missing IDs (RFC 8839 §5.1).
  class GeminiPeer extends RTCPeerConnection {
    override setRemoteDescription({ type, sdp }: RTCSessionDescriptionInit) {
      let index = 0;
      return super.setRemoteDescription({
        type,
        sdp: sdp?.replace(
          /^a=candidate: /gm,
          () => `a=candidate:gemini${++index} `,
        ),
      });
    }
  }
  return new GeminiPeer(configuration);
}

export class GeminiLiveSession implements ChatSession {
  private readonly abort = new AbortController();
  private readonly audio = new Audio();
  private microphone?: MediaStream;
  private transport?: InteractionWebRTCTransport;
  private session?: InteractionWebRTCConnection;

  constructor(private readonly options: GeminiSessionOptions) {}

  // The SDK owns SDP negotiation, media tracks and data channel framing.
  // Keep the microphone and the interaction across server-requested reconnects.
  async run(): Promise<void> {
    const { signal } = this.abort;
    try {
      signal.throwIfAborted();
      const microphone = await navigator.mediaDevices.getUserMedia({
        audio: {
          deviceId: this.options.microphoneDeviceId
            ? { exact: this.options.microphoneDeviceId }
            : undefined,
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
        },
      });
      if (signal.aborted) {
        for (const track of microphone.getTracks()) track.stop();
        return;
      }
      this.microphone = microphone;
      if (this.options.speakerDeviceId && "setSinkId" in this.audio) {
        await this.audio.setSinkId(this.options.speakerDeviceId);
      }

      signal.throwIfAborted();
      const { sessionId, chatApiKey, startMessage } =
        await this.options.createSession(signal);
      signal.throwIfAborted();
      if (!sessionId || !chatApiKey) {
        throw new Error("Missing Gemini Live session credentials.");
      }
      const client = new GoogleGenAI({
        apiKey: chatApiKey,
        apiVersion: "v1beta",
      });
      this.transport = new InteractionWebRTCTransport({
        mediaStream: microphone,
        audioElement: this.audio,
        peerConnectionFactory: createGeminiPeer,
      });

      let greeting = startMessage;
      while (!signal.aborted) {
        const session = await client.interactions.connect(
          sessionId,
          { transport: this.transport, api_version: "v1beta" },
          { timeout_ms: 30_000 },
        );
        if (signal.aborted) {
          session.detach();
          return;
        }
        this.session = session;
        if (greeting) {
          await session.send(greeting);
          greeting = "";
        }
        if (!(await this.receive(session))) return;
        session.detach();
        this.session = undefined;
      }
    } finally {
      this.stop();
    }
  }

  stop(): void {
    if (this.abort.signal.aborted) return;
    this.abort.abort();
    for (const track of this.microphone?.getTracks() ?? []) track.stop();
    this.audio.pause();
    this.audio.srcObject = null;
    const session = this.session;
    if (session) {
      // Cancel flushes the final event and closes the peer without waiting for a reply.
      void session.cancel().catch(() => session.detach());
    } else {
      // Also interrupt an in-flight SDP exchange.
      this.transport?.close();
    }
  }

  // Return true only when the server asks us to attach a new transport.
  private async receive(
    session: InteractionWebRTCConnection,
  ): Promise<boolean> {
    for await (const event of session.receive()) {
      if (this.abort.signal.aborted) return false;
      switch (event.event_type) {
        case "interaction.requires_reconnection":
          return true;
        case "interaction.status_update":
          if (event.status === "failed")
            throw new Error("Gemini Live session failed.");
          if (event.status === "idle") this.options.onSpeaking(false);
          if (event.status === "in_progress") this.options.onSpeaking(true);
          break;
        case "output.audio.start":
          this.options.onSpeaking(true);
          break;
        case "output.audio.stop":
        case "output.interrupted":
          this.options.onSpeaking(false);
          break;
        case "function_call": {
          const { call_id, name } = event;
          if (!call_id || !name)
            throw new Error("Incomplete Gemini Live tool call.");
          let result: { output: string } | { error: string };
          try {
            result = {
              output: invokeNavigationTool(
                this.options,
                name,
                event.arguments ?? {},
              ),
            };
          } catch (error) {
            result = {
              error: error instanceof Error ? error.message : String(error),
            };
          }
          await session.send({
            event_type: "function_result",
            call_id,
            name,
            is_error: "error" in result,
            result,
          });
          break;
        }
        case "error":
          throw new Error(event.error?.message ?? "Gemini Live session error.");
      }
    }
    return false;
  }
}
