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

import type { ModelTreeSelectProps } from '@/components/model-tree-select';
import { forwardRef } from 'react';
import type { ForwardRefExoticComponent, RefAttributes } from 'react';

export type DirectModelSelectComponent = ForwardRefExoticComponent<
  ModelTreeSelectProps & RefAttributes<HTMLButtonElement>
>;

export interface ModelReferenceSelectProps extends ModelTreeSelectProps {
  directModelSelect: DirectModelSelectComponent;
}

export const ModelReferenceSelect = forwardRef<
  HTMLButtonElement,
  ModelReferenceSelectProps
>(function ModelReferenceSelect(
  { directModelSelect: DirectModelSelect, ...props },
  ref,
) {
  return <DirectModelSelect {...props} ref={ref} />;
});
