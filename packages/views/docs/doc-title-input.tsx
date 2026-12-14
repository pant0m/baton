"use client";

import { useRef, type CompositionEvent, type KeyboardEvent, type Ref } from "react";

export function DocTitleInput({
  inputRef,
  ariaLabel,
  placeholder,
  value,
  readOnly = false,
  onChange,
  onEnter,
  onCompositionStart,
  onCompositionEnd,
}: {
  inputRef?: Ref<HTMLTextAreaElement>;
  ariaLabel: string;
  placeholder?: string;
  value: string;
  readOnly?: boolean;
  onChange: (nextValue: string) => void;
  onEnter?: () => void;
  onCompositionStart?: (event: CompositionEvent<HTMLTextAreaElement>) => void;
  onCompositionEnd?: (event: CompositionEvent<HTMLTextAreaElement>) => void;
}) {
  const composingRef = useRef(false);
  const replicated = value || placeholder || " ";

  function handleKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.nativeEvent.isComposing || composingRef.current || event.keyCode === 229) {
      return;
    }
    if (event.key === "Enter") {
      event.preventDefault();
      event.currentTarget.blur();
      onEnter?.();
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.currentTarget.blur();
    }
  }

  return (
    <div
      data-replicated-value={replicated}
      className="grid min-w-0 flex-1 after:invisible after:pointer-events-none after:col-start-1 after:row-start-1 after:min-w-0 after:whitespace-pre-wrap after:wrap-anywhere after:text-title after:font-semibold after:tracking-tight after:content-[attr(data-replicated-value)]"
    >
      <textarea
        ref={inputRef}
        rows={1}
        maxLength={300}
        aria-label={ariaLabel}
        placeholder={placeholder}
        readOnly={readOnly}
        value={value}
        onCompositionStart={(event) => {
          composingRef.current = true;
          onCompositionStart?.(event);
        }}
        onCompositionEnd={(event) => {
          composingRef.current = false;
          onCompositionEnd?.(event);
        }}
        onKeyDown={handleKeyDown}
        onChange={(event) => {
          if (readOnly) return;
          onChange(event.target.value.replace(/[\r\n]+/g, " "));
        }}
        className="col-start-1 row-start-1 min-w-0 resize-none overflow-hidden bg-transparent text-title font-semibold tracking-tight wrap-anywhere outline-none"
      />
    </div>
  );
}
