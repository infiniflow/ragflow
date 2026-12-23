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

import { z } from 'zod';

import { AvatarUpload } from '@/components/avatar-upload';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { Form, FormControl, FormItem, FormLabel } from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { Textarea } from '@/components/ui/textarea';
import { useFetchAgent } from '@/hooks/use-agent-request';
import { showPermissionField } from '@/ee/constants/feature-flags';
import { zodResolver } from '@hookform/resolvers/zod';
import { useCallback, useEffect } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

const formSchema = z.object({
  title: z.string().min(1, {}),
  avatar: z.string().optional().nullable(),
  description: z.string().optional().nullable(),
  permission: z.string().optional(),
});

export type SettingFormSchemaType = z.infer<typeof formSchema>;

export const AgentSettingId = 'agentSettingId';

type SettingFormProps = {
  submit: (values: SettingFormSchemaType) => void;
  readOnly?: boolean;
};

export function SettingForm({ submit, readOnly = false }: SettingFormProps) {
  const { t } = useTranslation('translation', { keyPrefix: 'flow.settings' });
  const { data } = useFetchAgent();

  const form = useForm<SettingFormSchemaType>({
    resolver: zodResolver(formSchema),
    defaultValues: {
      title: '',
      ...(showPermissionField ? { permission: 'me' } : {}),
    },
  });

  useEffect(() => {
    form.reset({
      title: data?.title,
      description: data?.description,
      avatar: data.avatar,
      ...(showPermissionField ? { permission: data?.permission } : {}),
    });
  }, [data, form]);

  const handleSubmit = useCallback(
    (values: SettingFormSchemaType) => {
      if (!readOnly) submit(values);
    },
    [readOnly, submit],
  );

  return (
    <Form {...form}>
      <form
        onSubmit={form.handleSubmit(handleSubmit)}
        className="space-y-8"
        id={AgentSettingId}
      >
        <RAGFlowFormItem name="title" label={t('title')} horizontal>
          <Input disabled={readOnly} />
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="avatar"
          label={t('photo')}
          horizontal
          className="!items-start"
        >
          <AvatarUpload disabled={readOnly}></AvatarUpload>
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="description"
          label={t('description')}
          horizontal
          className="!items-start"
        >
          <Textarea rows={4} disabled={readOnly} />
        </RAGFlowFormItem>

        {showPermissionField && (
          <RAGFlowFormItem
            name="permission"
            label={t('permissions')}
            tooltip={t('permissionsTip')}
            horizontal
          >
            {(field) => (
              <RadioGroup
                onValueChange={field.onChange}
                value={field.value}
                className="flex"
                disabled={readOnly}
              >
                <FormItem className="flex items-center gap-3">
                  <FormControl>
                    <RadioGroupItem value="me" id="me" />
                  </FormControl>
                  <FormLabel
                    className="font-normal !m-0 cursor-pointer"
                    htmlFor="me"
                  >
                    {t('me')}
                  </FormLabel>
                </FormItem>

                <FormItem className="flex items-center gap-3">
                  <FormControl>
                    <RadioGroupItem value="team" id="team" />
                  </FormControl>
                  <FormLabel
                    className="font-normal !m-0 cursor-pointer"
                    htmlFor="team"
                  >
                    {t('team')}
                  </FormLabel>
                </FormItem>
              </RadioGroup>
            )}
          </RAGFlowFormItem>
        )}
      </form>
    </Form>
  );
}
