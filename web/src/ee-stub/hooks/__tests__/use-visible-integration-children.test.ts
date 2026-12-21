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

import { McpIcon } from '@/layouts/components/app-sidebar/nav-icons';
import type { IntegrationChild } from '@/layouts/components/app-sidebar/navigation';
import { LucideBox } from 'lucide-react';
import { useVisibleIntegrationChildren } from '../use-visible-integration-children';

it('preserves all integration children in OSS', () => {
  const children: IntegrationChild[] = [
    {
      key: 'model',
      path: '/integrations/model',
      labelKey: 'sidebar.models',
      icon: LucideBox,
    },
    {
      key: 'model-group',
      path: '/integrations/model-group',
      labelKey: 'setting.modelGroup',
      icon: McpIcon,
    },
  ];

  expect(useVisibleIntegrationChildren(children)).toBe(children);
});
