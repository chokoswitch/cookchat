import { Button } from "@heroui/react";

import { useVoiceChat } from "../../components/ChatButton/useVoiceChat";

export default function ChatButton({
  recipeText,
  navigateToStep,
}: {
  recipeText: string;
  navigateToStep: (idx: number) => void;
}) {
  const { toggle, playing, error } = useVoiceChat({
    recipe: { case: "recipeText", value: recipeText },
    navigateToStep,
    navigateToIngredients: () => {},
  });

  return (
    <>
      {error && (
        <p role="alert" className="text-red-600 text-sm">
          {error}
        </p>
      )}
      <Button fullWidth onPress={toggle}>
        お喋り{playing ? "終了" : "スタート"}
      </Button>
    </>
  );
}
