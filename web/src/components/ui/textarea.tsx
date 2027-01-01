/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { cn } from '@/lib/utils';
import {
  ChangeEventHandler,
  ComponentProps,
  FocusEventHandler,
  forwardRef,
  TextareaHTMLAttributes,
  useCallback,
  useEffect,
  useRef,
  useState,
} from 'react';
interface TextareaProps extends Omit<
  TextareaHTMLAttributes<HTMLTextAreaElement>,
  'autoSize'
> {
  autoSize?: {
    minRows?: number;
    maxRows?: number;
  };
  resize?: 'none' | 'vertical' | 'horizontal' | 'both';
}
const Textarea = forwardRef<HTMLTextAreaElement, TextareaProps>(
  ({ className, autoSize, resize = 'vertical', ...props }, ref) => {
    const textareaRef = useRef<HTMLTextAreaElement>(null);
    const manualHeightRef = useRef<number | null>(null);
    const isAdjustingRef = useRef(false);
    // Depend on these values, not on the autoSize object: callers pass a new
    // object literal on every render, which re-measured (and briefly
    // collapsed) the textarea on every parent render, e.g. on each streamed
    // chunk of a chat answer.
    const hasAutoSize = !!autoSize;
    const maxRows = autoSize?.maxRows;
    // `rows` from props wins over minRows: {...props} is spread after it below.
    const rows = props.rows ?? autoSize?.minRows;
    const getLineHeight = (element: HTMLElement): number => {
      const style = window.getComputedStyle(element);
      return parseInt(style.lineHeight, 10) || 20;
    };
    const adjustHeight = useCallback(() => {
      if (!textareaRef.current || !hasAutoSize) return;
      const lineHeight = getLineHeight(textareaRef.current);
      const maxHeight = (maxRows || 3) * lineHeight;

      isAdjustingRef.current = true;
      textareaRef.current.style.height = 'auto';

      requestAnimationFrame(() => {
        if (!textareaRef.current) return;

        const scrollHeight = textareaRef.current.scrollHeight;
        const desiredHeight = Math.min(scrollHeight, maxHeight);
        const manualHeight = manualHeightRef.current;
        const nextHeight =
          manualHeight && manualHeight > desiredHeight
            ? manualHeight
            : desiredHeight;
        textareaRef.current.style.height = `${nextHeight}px`;
        isAdjustingRef.current = false;
      });
    }, [hasAutoSize, maxRows]);

    useEffect(() => {
      if (hasAutoSize) {
        adjustHeight();
      }
    }, [hasAutoSize, adjustHeight, props.value, rows]);

    useEffect(() => {
      if (typeof ref === 'function') {
        ref(textareaRef.current);
      } else if (ref) {
        ref.current = textareaRef.current;
      }
    }, [ref]);
    useEffect(() => {
      if (!textareaRef.current || !hasAutoSize || resize === 'none') {
        manualHeightRef.current = null;
        return;
      }
      const element = textareaRef.current;
      let prevHeight = element.getBoundingClientRect().height;
      const observer = new ResizeObserver((entries) => {
        if (isAdjustingRef.current) return;
        const entry = entries[0];
        if (!entry) return;
        const nextHeight = entry.contentRect.height;
        if (Math.abs(nextHeight - prevHeight) > 1) {
          manualHeightRef.current = nextHeight;
        }
        prevHeight = nextHeight;
      });
      observer.observe(element);
      return () => observer.disconnect();
    }, [hasAutoSize, resize]);

    const resizable = resize !== 'none';

    return (
      <textarea
        className={cn(
          'flex min-h-[80px] w-full bg-bg-input rounded-2xl border border-border-button px-3 py-2 text-base ring-offset-background placeholder:text-text-disabled focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent-primary focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50 md:text-sm',
          resizable ? 'overflow-auto' : 'overflow-hidden',
          className,
        )}
        rows={rows ?? undefined}
        style={{
          maxHeight:
            autoSize?.maxRows && !resizable
              ? `${autoSize.maxRows * 20}px`
              : undefined,
          resize,
        }}
        ref={textareaRef}
        {...props}
      />
    );
  },
);
Textarea.displayName = 'Textarea';

export { Textarea };

type Value = string | readonly string[] | number | undefined;

export const BlurTextarea = forwardRef<
  HTMLTextAreaElement,
  Omit<ComponentProps<'textarea'>, 'value' | 'onChange'> & {
    value: Value;
    onChange(value: string): void;
  }
>(function BlurTextarea({ value, onChange, ...props }, ref) {
  const [val, setVal] = useState<Value>();

  const handleChange: ChangeEventHandler<HTMLTextAreaElement> = useCallback(
    (e) => {
      setVal(e.target.value);
    },
    [],
  );

  const handleBlur: FocusEventHandler<HTMLTextAreaElement> = useCallback(
    (e) => {
      onChange?.(e.target.value);
    },
    [onChange],
  );

  useEffect(() => {
    setVal(value);
  }, [value]);

  return (
    <Textarea
      {...props}
      value={val}
      onBlur={handleBlur}
      onChange={handleChange}
      ref={ref}
    ></Textarea>
  );
});
