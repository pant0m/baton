const MAX_INPUT_HEIGHT = 384;
const MIN_INPUT_HEIGHT = 52;

/**
 * How tall the composer's input may grow, in px. It grows to 384px but never past half of the chat's height
 * (`surface`); in the quick chat window it also stops where the messages would drop below half of the window.
 * `transcript` and `input` are the current heights of the messages and of the input itself.
 */
export function composerInputLimit({ surface, transcript, input, compact }: {
  surface: number;
  transcript: number;
  input: number;
  compact: boolean;
}): number {
  if (surface <= 0) return MAX_INPUT_HEIGHT;
  const half = Math.floor(surface / 2);
  const limit = Math.min(MAX_INPUT_HEIGHT, half);
  if (!compact) return limit;
  const besidesInput = surface - transcript - input;
  return Math.max(MIN_INPUT_HEIGHT, Math.min(limit, half - besidesInput));
}
