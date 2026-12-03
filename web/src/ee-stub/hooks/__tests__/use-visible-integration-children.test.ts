import { McpIcon } from '@/layouts/components/app-sidebar/navigation';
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
