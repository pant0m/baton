"use client";

import { Button, CloseIcon, popoverEnterClassName } from "@baton/ui";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { t } from "../i18n";
import { applyVocabularyCorrections, useWorkspaceVocabulary } from "./voice-vocabulary-store";

export interface SpeechRecognitionAlternativeLike {
  readonly transcript: string;
  readonly confidence?: number;
}

export interface SpeechRecognitionResultLike {
  readonly isFinal?: boolean;
  readonly length: number;
  readonly [index: number]: SpeechRecognitionAlternativeLike | undefined;
}

export interface SpeechRecognitionResultListLike {
  readonly length: number;
  readonly [index: number]: SpeechRecognitionResultLike | undefined;
}

export interface SpeechRecognitionEventLike {
  readonly resultIndex?: number;
  readonly results: SpeechRecognitionResultListLike;
}

export interface SpeechRecognitionErrorEventLike {
  readonly error?: string;
  readonly message?: string;
}

export interface SpeechRecognitionInstanceLike {
  lang: string;
  continuous: boolean;
  interimResults: boolean;
  onresult: ((event: SpeechRecognitionEventLike) => void) | null;
  onerror: ((event: SpeechRecognitionErrorEventLike) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
  abort?: () => void;
}

export type SpeechRecognitionConstructorLike = new () => SpeechRecognitionInstanceLike;

type SpeechWindow = Window & {
  SpeechRecognition?: SpeechRecognitionConstructorLike;
  webkitSpeechRecognition?: SpeechRecognitionConstructorLike;
};

function getSpeechRecognitionConstructor(): SpeechRecognitionConstructorLike | undefined {
  if (typeof window === "undefined") return undefined;
  const speechWindow = window as SpeechWindow;
  return speechWindow.SpeechRecognition ?? speechWindow.webkitSpeechRecognition;
}

function resolveRecognitionLang(): "zh-CN" | "en-US" {
  if (typeof document === "undefined") return "zh-CN";
  const docLang = document.documentElement.lang?.trim().toLowerCase() ?? "";
  return docLang.startsWith("en") ? "en-US" : "zh-CN";
}

function MicIcon({ muted = false }: { muted?: boolean }) {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      className="size-3.5 shrink-0"
    >
      <rect x="5.5" y="1.75" width="5" height="7.5" rx="2.5" />
      <path d="M3.25 7.5a4.75 4.75 0 0 0 9.5 0" />
      <path d="M8 12.25v2" />
      <path d="M5.75 14.25h4.5" />
      {muted && <path d="M2.25 2.25l11.5 11.5" />}
    </svg>
  );
}

export interface VoiceDictationButtonProps {
  onTranscript: (text: string) => void;
  workspaceId?: string;
  knownTerms?: readonly string[];
  disabled?: boolean;
}

export function VoiceDictationButton({
  onTranscript,
  workspaceId,
  knownTerms = [],
  disabled = false,
}: VoiceDictationButtonProps) {
  const { terms: customTerms, addTerm, removeTerm } = useWorkspaceVocabulary(workspaceId);
  const [listening, setListening] = useState(false);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const [vocabOpen, setVocabOpen] = useState(false);
  const [termInput, setTermInput] = useState("");

  const containerRef = useRef<HTMLDivElement>(null);
  const recognitionRef = useRef<SpeechRecognitionInstanceLike | null>(null);
  const mountedRef = useRef(true);
  const onTranscriptRef = useRef(onTranscript);
  onTranscriptRef.current = onTranscript;

  const mergedTerms = useMemo(() => {
    const merged: string[] = [...customTerms];
    for (const item of knownTerms) {
      if (item.trim()) merged.push(item);
    }
    return merged;
  }, [customTerms, knownTerms]);

  const mergedTermsRef = useRef(mergedTerms);
  mergedTermsRef.current = mergedTerms;

  const popoverId = useId();
  const inputId = useId();

  const speechCtor = getSpeechRecognitionConstructor();
  const supported = typeof speechCtor === "function";

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      const active = recognitionRef.current;
      recognitionRef.current = null;
      if (active) {
        active.onresult = null;
        active.onerror = null;
        active.onend = null;
        try {
          active.stop();
        } catch {
          // Ignore stop errors during teardown.
        }
      }
    };
  }, []);

  useEffect(() => {
    if (!disabled || !recognitionRef.current) return;
    const active = recognitionRef.current;
    recognitionRef.current = null;
    setListening(false);
    try {
      active.stop();
    } catch {
      // Ignore stop errors when editor becomes disabled.
    }
  }, [disabled]);

  useEffect(() => {
    if (!vocabOpen) return;
    const handlePointerDown = (event: MouseEvent) => {
      if (!containerRef.current?.contains(event.target as Node)) {
        setVocabOpen(false);
      }
    };
    document.addEventListener("mousedown", handlePointerDown);
    return () => document.removeEventListener("mousedown", handlePointerDown);
  }, [vocabOpen]);

  function stopRecognition() {
    const active = recognitionRef.current;
    recognitionRef.current = null;
    setListening(false);
    if (!active) return;
    try {
      active.stop();
    } catch {
      // Ignore stop errors if already ended.
    }
  }

  function toggleRecognition() {
    if (disabled) return;
    if (listening || recognitionRef.current) {
      stopRecognition();
      return;
    }
    const Ctor = getSpeechRecognitionConstructor();
    if (!Ctor) {
      setErrorMessage(t("voiceDictationUnsupported"));
      return;
    }

    setErrorMessage(null);
    setVocabOpen(false);

    try {
      const instance = new Ctor();
      instance.lang = resolveRecognitionLang();
      instance.continuous = true;
      instance.interimResults = true;

      instance.onresult = event => {
        const results = event?.results;
        if (!results) return;
        const startIdx = typeof event.resultIndex === "number" ? event.resultIndex : 0;
        const chunks: string[] = [];
        for (let idx = startIdx; idx < results.length; idx += 1) {
          const item = results[idx];
          if (!item || item.isFinal === false) continue;
          const rawText = item[0]?.transcript?.trim();
          if (rawText) chunks.push(rawText);
        }
        if (chunks.length === 0) return;
        const rawTranscript = chunks.join(" ");
        const corrected = applyVocabularyCorrections(rawTranscript, mergedTermsRef.current);
        onTranscriptRef.current(corrected);
      };

      instance.onerror = event => {
        recognitionRef.current = null;
        if (!mountedRef.current) return;
        setListening(false);
        const code = event?.error ?? "";
        if (code === "aborted") return;
        if (code === "not-allowed" || code === "service-not-allowed") {
          setErrorMessage(t("voiceDictationPermissionDenied"));
        } else if (code === "no-speech") {
          setErrorMessage(t("voiceDictationNoSpeech"));
        } else {
          setErrorMessage(t("voiceDictationErrorGeneric"));
        }
      };

      instance.onend = () => {
        if (recognitionRef.current === instance) {
          recognitionRef.current = null;
        }
        if (mountedRef.current) {
          setListening(false);
        }
      };

      recognitionRef.current = instance;
      setListening(true);
      instance.start();
    } catch {
      recognitionRef.current = null;
      setListening(false);
      setErrorMessage(t("voiceDictationErrorGeneric"));
    }
  }

  function handleAddTerm() {
    const trimmed = termInput.trim();
    if (!trimmed) return;
    addTerm(trimmed);
    setTermInput("");
  }

  const micLabel = !supported
    ? t("voiceDictationUnsupported")
    : listening
      ? t("voiceDictationStop")
      : t("voiceDictationStart");

  return (
    <div ref={containerRef} className="relative inline-flex flex-wrap items-center gap-1">
      <button
        type="button"
        disabled={disabled || !supported}
        aria-label={micLabel}
        aria-pressed={supported ? listening : undefined}
        title={micLabel}
        onMouseDown={event => event.preventDefault()}
        onClick={toggleRecognition}
        onContextMenu={event => {
          event.preventDefault();
          if (!disabled) setVocabOpen(prev => !prev);
        }}
        className={`inline-flex min-h-7 items-center gap-1.5 rounded-control border px-2 text-caption transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-55 ${
          listening
            ? "cursor-pointer border-error/50 bg-error/10 font-medium text-error"
            : "cursor-pointer border-transparent bg-transparent text-muted hover:bg-surface-subtle hover:text-ink"
        }`}
      >
        {listening ? (
          <span
            data-testid="voice-recording-indicator"
            aria-hidden="true"
            className="size-2 animate-pulse rounded-full bg-error motion-reduce:animate-none"
          />
        ) : (
          <MicIcon muted={!supported} />
        )}
        {listening && <span>{t("voiceDictationListening")}</span>}
      </button>

      <button
        type="button"
        disabled={disabled}
        aria-label={t("voiceVocabPopoverLabel")}
        aria-expanded={vocabOpen}
        aria-controls={vocabOpen ? popoverId : undefined}
        title={t("voiceVocabPopoverLabel")}
        onMouseDown={event => event.preventDefault()}
        onClick={() => setVocabOpen(prev => !prev)}
        className={`inline-flex min-h-7 cursor-pointer items-center gap-1 rounded-control px-1.5 text-dense transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-55 ${
          vocabOpen
            ? "bg-info-surface text-info-ink"
            : "text-muted hover:bg-surface-subtle hover:text-ink"
        }`}
      >
        <span>{t("voiceVocabButton")}</span>
        {customTerms.length > 0 && (
          <span className="rounded-full bg-surface-subtle px-1 text-dense tabular-nums">
            {customTerms.length}
          </span>
        )}
      </button>

      {errorMessage && (
        <span role="alert" className="text-dense text-error">
          {errorMessage}
        </span>
      )}

      {vocabOpen && (
        <div
          id={popoverId}
          role="dialog"
          aria-label={t("voiceVocabPopoverLabel")}
          onKeyDown={event => {
            if (event.key === "Escape") {
              event.preventDefault();
              event.stopPropagation();
              setVocabOpen(false);
            }
          }}
          className={`absolute bottom-full left-0 z-30 mb-1.5 grid w-64 max-w-[calc(100vw-2rem)] gap-2 rounded-panel border border-divider bg-surface p-3 text-caption shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-bottom-left", above: true })}`}
        >
          <div className="grid gap-0.5">
            <span className="font-semibold text-ink">{t("voiceVocabPopoverLabel")}</span>
            <span className="text-dense text-muted">{t("voiceVocabHint")}</span>
            {!supported && (
              <span className="text-dense text-muted">{t("voiceDictationUnsupported")}</span>
            )}
          </div>

          <div className="flex items-center gap-1.5">
            <label htmlFor={inputId} className="sr-only">
              {t("voiceVocabPopoverLabel")}
            </label>
            <input
              id={inputId}
              type="text"
              value={termInput}
              placeholder={t("voiceVocabInputPlaceholder")}
              onChange={event => setTermInput(event.currentTarget.value)}
              onKeyDown={event => {
                if (event.nativeEvent.isComposing) return;
                if (event.key === "Enter") {
                  event.preventDefault();
                  event.stopPropagation();
                  handleAddTerm();
                }
              }}
              className="min-h-7 min-w-0 flex-1 rounded-control border border-divider bg-canvas px-2 py-1 text-caption text-ink placeholder:text-muted focus:border-action focus:outline-none"
            />
            <Button
              type="button"
              size="sm"
              className="min-h-7 shrink-0 px-2.5 text-dense"
              onClick={handleAddTerm}
            >
              {t("voiceVocabAdd")}
            </Button>
          </div>

          {customTerms.length === 0 ? (
            <p className="text-dense text-muted">{t("voiceVocabEmpty")}</p>
          ) : (
            <ul className="flex max-h-32 flex-wrap gap-1 overflow-y-auto">
              {customTerms.map(term => (
                <li
                  key={term}
                  className="inline-flex items-center gap-1 rounded-full border border-divider bg-surface-subtle px-2 py-0.5 text-dense text-ink"
                >
                  <span>{term}</span>
                  <button
                    type="button"
                    aria-label={t("voiceVocabRemoveAria", { term })}
                    onClick={() => removeTerm(term)}
                    className="inline-flex size-3.5 cursor-pointer items-center justify-center rounded-full text-muted hover:bg-surface hover:text-ink"
                  >
                    <CloseIcon />
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}
