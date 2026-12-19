import { HiMicrophone, HiStop } from "react-icons/hi2";
import { twMerge } from "tailwind-merge";

import { useVoiceChat } from "./useVoiceChat";

export function ChatButton({
  className,
  recipeId,
  planId,
  navigateToStep,
  navigateToIngredients,
  prompt,
}: {
  className?: string;
  recipeId: string;
  planId: string;
  navigateToStep?: (idx: number) => void;
  navigateToIngredients?: () => void;
  prompt?: string;
}) {
  const { toggle, error, playing, speaking, waiting } = useVoiceChat({
    recipe: recipeId
      ? { case: "recipeId", value: recipeId }
      : { case: "planId", value: planId },
    prompt,
    navigateToStep,
    navigateToIngredients,
  });

  return (
    <div
      className={twMerge(
        "flex flex-col items-center gap-2 text-yellow font-semibold",
        className,
      )}
    >
      {error && (
        <p role="alert" className="text-red-600 text-sm">
          {error}
        </p>
      )}
      <div className="relative">
        {/* Play animation after assistant finishes speaking. */}
        {playing && waiting && <span className="mic-ping" />}
        <button
          type="button"
          onClick={toggle}
          className={twMerge(
            playing && speaking ? "bg-gray-400" : "bg-yellow-400",
            "z-10 rounded-full size-18 md:size-50 flex items-center justify-center cursor-pointer",
          )}
        >
          {!playing ? (
            <HiMicrophone className="text-white size-6 md:size-16" />
          ) : waiting ? (
            <div className="text-white text-lg">話して</div>
          ) : (
            <HiStop className="text-white size-6 md:size-16" />
          )}
        </button>
      </div>
      <button
        type="button"
        onClick={toggle}
        className={twMerge(
          "rounded-2xl py-1 px-2 bg-yellow-400 font-light text-white text-xs",
          playing && "invisible",
        )}
      >
        COOPiiと話す
      </button>
    </div>
  );
}
