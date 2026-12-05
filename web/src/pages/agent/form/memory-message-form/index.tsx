import { useSyncExternalFormErrors } from '@/components/pipeline-operator-tabs/use-sync-external-form-errors';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { Form } from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { zodResolver } from '@hookform/resolvers/zod';
import { memo } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { initialMemoryMessageValues } from '../../constant';
import { useFormChangeCallback } from '../../hooks/use-form-change-callback';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';

const outputList = buildOutputList(initialMemoryMessageValues.outputs);

const FormSchema = z.object({
  window_chars: z.coerce.number().int().min(200).max(20000),
  window_turns: z.coerce.number().int().min(1).max(200),
  window_gap_minutes: z.coerce.number().int().min(1).max(1440),
});

export type MemoryMessageFormSchemaType = z.infer<typeof FormSchema>;

const MemoryMessageForm = ({
  node,
  onValuesChange,
  hideOutputs,
  externalErrors,
}: INextOperatorForm) => {
  const { t } = useTranslation();
  const defaultValues = useFormValues(initialMemoryMessageValues, node);

  const form = useForm<MemoryMessageFormSchemaType>({
    defaultValues,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useSyncExternalFormErrors(form, externalErrors);

  useWatchFormChange(node?.id, form);
  useFormChangeCallback(form, onValuesChange);

  return (
    <Form {...form}>
      <FormWrapper>
        <RAGFlowFormItem
          name="window_chars"
          label={t('flow.memoryWindowChars')}
          tooltip={t('flow.memoryWindowCharsTip')}
        >
          {(field) => <Input type="number" {...field} />}
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="window_turns"
          label={t('flow.memoryWindowTurns')}
          tooltip={t('flow.memoryWindowTurnsTip')}
        >
          {(field) => <Input type="number" {...field} />}
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="window_gap_minutes"
          label={t('flow.memoryWindowGapMinutes')}
          tooltip={t('flow.memoryWindowGapMinutesTip')}
        >
          {(field) => <Input type="number" {...field} />}
        </RAGFlowFormItem>
      </FormWrapper>
      {!hideOutputs && (
        <div className="p-5">
          <Output list={outputList}></Output>
        </div>
      )}
    </Form>
  );
};

export default memo(MemoryMessageForm);
