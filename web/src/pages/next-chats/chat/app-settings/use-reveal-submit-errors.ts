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

import { useCallback, useLayoutEffect, useRef, useState } from 'react';

// Elements that flag a validation error: the control marked by FormControl or
// the message paragraph rendered by FormMessage.
const ErrorIndicatorSelector =
  '[aria-invalid="true"], [id$="-form-item-message"]';

/**
 * Reveals validation errors after an invalid submit: expands every collapsed
 * settings section and scrolls the first error into view. The signal counter
 * re-triggers the layout effect on every invalid submit, even when the
 * sections are already open.
 */
export function useRevealSubmitErrors() {
  const [modelSettingOpen, setModelSettingOpen] = useState(false);
  const [advancedSettingOpen, setAdvancedSettingOpen] = useState(false);
  const [naiveSettingOpen, setNaiveSettingOpen] = useState(false);
  const [agenticSettingOpen, setAgenticSettingOpen] = useState(false);
  const [invalidSubmitSignal, setInvalidSubmitSignal] = useState(0);
  const formContainerRef = useRef<HTMLFormElement>(null);

  const handleInvalidSubmit = useCallback(() => {
    setModelSettingOpen(true);
    setAdvancedSettingOpen(true);
    setNaiveSettingOpen(true);
    setAgenticSettingOpen(true);
    setInvalidSubmitSignal((signal) => signal + 1);
  }, []);

  useLayoutEffect(() => {
    if (invalidSubmitSignal === 0) {
      return;
    }
    const firstErrorIndicator =
      formContainerRef.current?.querySelector<HTMLElement>(
        ErrorIndicatorSelector,
      );
    firstErrorIndicator?.scrollIntoView({
      behavior: 'smooth',
      block: 'center',
    });
  }, [invalidSubmitSignal]);

  return {
    formContainerRef,
    handleInvalidSubmit,
    modelSettingOpen,
    onModelSettingOpenChange: setModelSettingOpen,
    advancedSettingOpen,
    onAdvancedSettingOpenChange: setAdvancedSettingOpen,
    naiveSettingOpen,
    onNaiveSettingOpenChange: setNaiveSettingOpen,
    agenticSettingOpen,
    onAgenticSettingOpenChange: setAgenticSettingOpen,
  };
}
