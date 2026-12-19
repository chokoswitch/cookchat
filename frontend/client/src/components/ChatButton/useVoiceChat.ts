import {
  type StartChatRequest,
  StartChatRequest_ModelProvider,
} from "@cookchat/frontend-api";
import { useCallback, useEffect, useRef, useState } from "react";

import { useFrontendQueries } from "../../hooks/rpc";
import { useSettingsStore } from "../../stores";

import { OpenAILiveSession } from "./sessions/OpenAILiveSession";
import { OpenAIRealtimeSession } from "./sessions/OpenAIRealtimeSession";
import type { ChatSession, NavigationCallbacks } from "./sessions/types";

type VoiceChatOptions = Partial<NavigationCallbacks> & {
  recipe: StartChatRequest["recipe"];
  prompt?: string;
};

type Call = {
  abort: AbortController;
  session?: ChatSession;
};

export function useVoiceChat({
  recipe,
  prompt,
  navigateToStep,
  navigateToIngredients,
}: VoiceChatOptions) {
  const active = useRef<Call | null>(null);
  const [phase, setPhase] = useState<"off" | "active" | "speaking" | "waiting">(
    "off",
  );
  const [error, setError] = useState<string>();
  const frontendQueries = useFrontendQueries();
  const settings = useSettingsStore();

  const stop = useCallback(() => {
    const call = active.current;
    active.current = null;
    call?.abort.abort();
    call?.session?.stop();
  }, []);

  useEffect(() => stop, [stop]);

  async function toggle() {
    if (active.current) {
      stop();
      setPhase("off");
      return;
    }
    if (!navigateToStep || !navigateToIngredients) return;

    const call: Call = { abort: new AbortController() };
    active.current = call;
    setError(undefined);
    setPhase("active");
    const finish = (err?: unknown) => {
      if (active.current !== call) return;
      stop();
      setPhase("off");
      if (err) setError(err instanceof Error ? err.message : String(err));
    };

    // Free-form recipe chat has always used Gemini.
    const useOpenAI = recipe.case !== "recipeText" && settings.useOpenAI;
    const request = {
      recipe,
      modelProvider: useOpenAI
        ? StartChatRequest_ModelProvider.OPENAI
        : StartChatRequest_ModelProvider.GOOGLE_GENAI,
      llmPrompt: prompt,
      model: useOpenAI ? settings.model : undefined,
    };
    const options = {
      navigateToStep,
      navigateToIngredients,
      microphoneDeviceId: settings.microphoneDeviceId || undefined,
      speakerDeviceId: settings.speakerDeviceId || undefined,
    };

    try {
      if (!useOpenAI) {
        const { GeminiLiveSession } = await import(
          "./sessions/GeminiLiveSession"
        );
        if (active.current !== call) return;
        const session = new GeminiLiveSession({
          ...options,
          createSession: (signal) =>
            frontendQueries.startChatSession(request, signal),
          onSpeaking: (speaking) => {
            if (active.current === call)
              setPhase(speaking ? "speaking" : "waiting");
          },
        });
        call.session = session;
        await session.run();
        finish();
      } else if (settings.model === "gpt-live-1") {
        const session = new OpenAILiveSession({
          ...options,
          createSession: (sdpOffer, signal) =>
            frontendQueries.startChatSession({ ...request, sdpOffer }, signal),
          onError: finish,
          onClosed: finish,
        });
        call.session = session;
        await session.start();
        if (active.current === call) setPhase("waiting");
      } else {
        const res = await frontendQueries.startChatSession(
          request,
          call.abort.signal,
        );
        if (active.current !== call) return;
        const session = new OpenAIRealtimeSession();
        call.session = session;
        await session.start({
          apiKey: res.chatApiKey,
          model: res.chatModel,
          instructions: res.chatInstructions,
          startMessage: res.startMessage,
          navigateToStep,
          navigateToIngredients,
        });
      }
    } catch (err) {
      finish(err);
    }
  }

  return {
    toggle,
    error,
    playing: phase !== "off",
    speaking: phase === "speaking",
    waiting: phase === "waiting",
  };
}
