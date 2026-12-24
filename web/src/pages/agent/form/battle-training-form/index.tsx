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

import { FormContainer } from '@/components/form-container';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { TopNFormField } from '@/components/top-n-item';
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
  useFormField,
} from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { useTranslate } from '@/hooks/common-hooks';
import { zodResolver } from '@hookform/resolvers/zod';
import {
  type ComponentPropsWithoutRef,
  type ComponentRef,
  forwardRef,
  memo,
  useMemo,
} from 'react';
import { useForm, useFormContext } from 'react-hook-form';
import { z } from 'zod';
import {
  BattleTrainingOperation,
  initialBattleTrainingValues,
} from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { QueryVariable } from '../components/query-variable';

const BattleTrainingOperationLabelKeys: Record<
  BattleTrainingOperation,
  string
> = {
  [BattleTrainingOperation.Ladder]: 'battleTrainingOperationLadder',
  [BattleTrainingOperation.Bot]: 'battleTrainingOperationBot',
  [BattleTrainingOperation.Matches]: 'battleTrainingOperationMatches',
  [BattleTrainingOperation.Live]: 'battleTrainingOperationLive',
};

const LabeledSelect = forwardRef<
  ComponentRef<typeof SelectWithSearch>,
  ComponentPropsWithoutRef<typeof SelectWithSearch>
>(function LabeledSelect(props, ref) {
  const { formItemId } = useFormField();
  return <SelectWithSearch {...props} triggerId={formItemId} ref={ref} />;
});

export const BattleTrainingFormPartialSchema = {
  operation: z.string().optional(),
  bot_name: z.string().optional(),
  top_n: z.coerce.number(),
};

// An imported DSL may omit top_n; the slider would then register 0, which the
// backend rejects, so fall back to the default the node is created with.
export function withBattleTrainingTopNDefault<T extends Record<string, any>>(
  values: T,
): T {
  if (values?.top_n !== undefined && values?.top_n !== null) {
    return values;
  }
  return { ...values, top_n: initialBattleTrainingValues.top_n };
}

export function BattleTrainingWidgets() {
  const { t } = useTranslate('flow');
  const form = useFormContext();

  const operationOptions = useMemo(
    () =>
      Object.values(BattleTrainingOperation).map((x) => ({
        value: x,
        label: t(BattleTrainingOperationLabelKeys[x]),
      })),
    [t],
  );

  return (
    <>
      <FormField
        control={form.control}
        name={'operation'}
        render={({ field }) => (
          <FormItem>
            <FormLabel tooltip={t('battleTrainingOperationTip')}>
              {t('battleTrainingOperation')}
            </FormLabel>
            <FormControl>
              <LabeledSelect {...field} options={operationOptions} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name={'bot_name'}
        render={({ field }) => (
          <FormItem>
            <FormLabel tooltip={t('battleTrainingBotNameTip')}>
              {t('battleTrainingBotName')}
            </FormLabel>
            <FormControl>
              <Input {...field} placeholder="bot-name" />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <TopNFormField max={100}></TopNFormField>
    </>
  );
}

const BattleTrainingOutputList = buildOutputList(
  initialBattleTrainingValues.outputs,
);

function BattleTrainingForm({ node }: INextOperatorForm) {
  const defaultValues = withBattleTrainingTopNDefault(useFormValues(initialBattleTrainingValues, node));
  const FormSchema = useMemo(
    () => z.object({ query: z.string(), ...BattleTrainingFormPartialSchema }),
    [],
  );

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <QueryVariable></QueryVariable>
          <BattleTrainingWidgets></BattleTrainingWidgets>
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={BattleTrainingOutputList}></Output>
      </div>
    </Form>
  );
}

export default memo(BattleTrainingForm);
