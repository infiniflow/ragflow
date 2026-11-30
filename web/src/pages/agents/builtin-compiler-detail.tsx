import { TemplateConfiguration } from '@/components/compilation-template-group/components/template-configuration';
import { FormSchemaType } from '@/components/compilation-template-group/schema';
import { transformDetailToForm } from '@/components/compilation-template-group/utils';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Form } from '@/components/ui/form';
import { Spin } from '@/components/ui/spin';
import { useFetchBuiltinCompilationTemplates } from '@/hooks/use-compilation-template-request';
import type { ICompilationTemplateBuiltin } from '@/interfaces/database/compilation-template';
import { useCallback, useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import type { IBuiltinCompilerItem } from './builtin-compiler-list';
import { useCopyBuiltinCompiler } from './use-copy-builtin-compiler';

// A shipped compiler is inspected with the view the operator editor uses — not a
// raw config dump — so what is shown is exactly what a copy starts from. The
// fields are disabled through the form (which also covers keyboard focus), and
// the view is pointer-inert apart from its section tabs, so the configuration
// stays browsable but nothing on it can be changed.
const ReadOnlyControls =
  'pointer-events-none [&_[role=tab]]:pointer-events-auto';

function CompilerConfigurationView({
  template,
  builtins,
  kindOptions,
}: {
  template: ICompilationTemplateBuiltin;
  builtins: ICompilationTemplateBuiltin[];
  kindOptions: { label: string; value: string }[];
}) {
  const defaultValues = useMemo<FormSchemaType>(() => {
    const builtTemplate = transformDetailToForm({
      id: template.id,
      name: template.display_name || template.id,
      description: template.description,
      kind: template.kind,
      config: template.config,
    });
    return {
      name: builtTemplate.name,
      description: builtTemplate.description,
      avatar: '',
      templates: [builtTemplate],
    };
  }, [template]);

  const form = useForm<FormSchemaType>({ disabled: true, defaultValues });

  return (
    <Form {...form}>
      <div className={ReadOnlyControls}>
        <TemplateConfiguration
          form={form}
          builtins={builtins}
          kindOptions={kindOptions}
          selectedTemplateIndex={0}
        />
      </div>
    </Form>
  );
}

/**
 * BuiltinCompilerDetail shows a shipped compiler as it is defined, using the
 * operator configuration view. A built-in compiler is shared by every tenant,
 * so the dialog is read-only — copying it into a template group is the only way
 * to get an editable version.
 */
export function BuiltinCompilerDetail({
  compiler,
  open,
  onOpenChange,
}: {
  compiler: IBuiltinCompilerItem | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation();
  const {
    data: builtins,
    kindOptions,
    loading,
  } = useFetchBuiltinCompilationTemplates();
  const { copy, copying } = useCopyBuiltinCompiler();

  const template = useMemo(
    () => builtins.find((item) => item.id === compiler?.id),
    [builtins, compiler?.id],
  );

  const handleClose = useCallback(() => {
    onOpenChange(false);
  }, [onOpenChange]);

  const handleInteractOutside = useCallback((event: Event) => {
    // The configuration is scrollable; a stray press on the overlay would
    // discard where the reader was.
    event.preventDefault();
  }, []);

  const handleCopy = useCallback(async () => {
    if (!template) {
      return;
    }
    const created = await copy(template);
    if (created) {
      onOpenChange(false);
    }
  }, [copy, onOpenChange, template]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {/* Radix always points aria-describedby at a description slot. A shipped
          compiler without a description renders no such element, so the
          attribute is dropped rather than naming a missing id. */}
      <DialogContent
        className="max-w-4xl"
        onInteractOutside={handleInteractOutside}
        {...(compiler?.description ? {} : { 'aria-describedby': undefined })}
      >
        <DialogHeader>
          <DialogTitle className="flex min-w-0 flex-wrap items-center gap-2 pr-8">
            <span className="min-w-0 break-words">
              {compiler?.display_name || compiler?.id}
            </span>
            <Badge variant="secondary">{t('common.readOnly')}</Badge>
          </DialogTitle>
          {compiler?.description && (
            <DialogDescription className="line-clamp-2 break-words">
              {compiler.description}
            </DialogDescription>
          )}
        </DialogHeader>
        <div className="max-h-[60vh] overflow-auto">
          {loading ? (
            <div className="flex justify-center py-10">
              <Spin />
            </div>
          ) : template ? (
            <CompilerConfigurationView
              key={template.id}
              template={template}
              builtins={builtins}
              kindOptions={kindOptions}
            />
          ) : (
            <p className="py-10 text-center text-sm text-text-secondary">
              {t('common.noData')}
            </p>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={handleClose}>
            {t('common.close')}
          </Button>
          <Button onClick={handleCopy} disabled={!template || copying}>
            {t('common.copy')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
