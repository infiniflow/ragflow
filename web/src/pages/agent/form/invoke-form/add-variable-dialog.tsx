import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { IModalProps } from '@/interfaces/common';
import { zodResolver } from '@hookform/resolvers/zod';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { QueryVariable } from '../components/query-variable';
import { AddVariableFormSchema, AddVariableFormValues } from './schema';

type AddVariableFormProps = {
  existingKeys: string[];
  submit(values: AddVariableFormValues): void;
};

type AddVariableDialogProps = AddVariableFormProps &
  IModalProps<AddVariableFormValues>;

const FormId = 'InvokeParameterForm';

function AddVariableForm({ existingKeys, submit }: AddVariableFormProps) {
  const { t } = useTranslation();

  const FormSchema = AddVariableFormSchema.superRefine(
    ({ key, ref }, context) => {
      const trimmedKey = key.trim();
      if (!trimmedKey) {
        context.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['key'],
          message: t('flow.invokeParamsNameRequired'),
        });
      } else if (existingKeys.includes(trimmedKey)) {
        context.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['key'],
          message: t('flow.invokeParamsKeyDuplicate'),
        });
      }

      if (!ref) {
        context.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['ref'],
          message: t('flow.invokeParamsRefRequired'),
        });
      }
    },
  );

  const form = useForm<AddVariableFormValues>({
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
    defaultValues: {
      key: '',
      ref: '',
    },
  });

  const onSubmit = (data: AddVariableFormValues) => {
    submit({ ...data, key: data.key.trim() });
  };

  return (
    <Form {...form}>
      <form
        onSubmit={form.handleSubmit(onSubmit)}
        id={FormId}
        className="space-y-5"
        autoComplete="off"
      >
        <FormField
          name="key"
          control={form.control}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('flow.key')}</FormLabel>
              <FormControl>
                <Input {...field} autoComplete="off" />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <QueryVariable name="ref" label={t('flow.ref')} />
      </form>
    </Form>
  );
}

export function AddVariableDialog({
  existingKeys,
  hideModal,
  submit,
}: AddVariableDialogProps) {
  const { t } = useTranslation();

  return (
    <Dialog open onOpenChange={hideModal}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('flow.variableSettings')}</DialogTitle>
        </DialogHeader>
        <AddVariableForm
          existingKeys={existingKeys}
          submit={submit}
        ></AddVariableForm>
        <DialogFooter>
          <Button type="submit" form={FormId}>
            {t('modal.okText')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
