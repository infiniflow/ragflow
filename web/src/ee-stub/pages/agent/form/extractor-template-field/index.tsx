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

import type { Control } from 'react-hook-form';

/**
 * The shared extractor form mounts this slot in every build; without an
 * extra extraction mode registered here there is nothing to render and no
 * group is hidden.
 */
export const ExtractorTemplateField: (props: {
  fixed?: boolean;
  enabled: boolean;
}) => null = () => null;

export const ExtractorExtraFields = () => null;

export const useExtractorTemplateExclusive: (
  control: Control<any>,
) => boolean = () => false;
