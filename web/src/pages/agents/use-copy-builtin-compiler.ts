import message from '@/components/ui/message';
import { useCreateCompilationTemplateGroup } from '@/hooks/use-compilation-template-group-request';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { ICompilationTemplateBuiltin } from '@/interfaces/database/compilation-template';
import type { ICompilationTemplateConfigRequest } from '@/interfaces/request/compilation-template';
import i18n from '@/locales/config';
import { useCallback } from 'react';

// useCopyBuiltinCompiler turns a read-only built-in compiler into a user-owned
// compilation template group and opens it for editing. The compiler itself is a
// product asset shared by every tenant, so it is never edited in place; a copy
// is the only writable form it has.
//
// The config is forwarded exactly as the palette returned it: the copy has to
// compile the same way the shipped compiler does, so it must not be rebuilt
// from the editor's form defaults.
export function useCopyBuiltinCompiler() {
  const { navigateToCompilationEditor } = useNavigatePage();
  const { createGroup, loading } = useCreateCompilationTemplateGroup();

  const copy = useCallback(
    async (template: ICompilationTemplateBuiltin) => {
      const name = template.display_name?.trim() || template.id;
      const {
        code,
        message: errorMessage,
        data,
      } = await createGroup({
        name: i18n.t('flow.copyOfAgentName', {
          name,
          defaultValue: `${name} (Copy)`,
        }),
        templates: [
          {
            name,
            description: template.description,
            kind: template.kind,
            config: template.config as ICompilationTemplateConfigRequest,
          },
        ],
      });

      if (code !== 0) {
        message.error(errorMessage ?? i18n.t('message.requestError'));
        return null;
      }
      if (data?.id) {
        navigateToCompilationEditor(data.id);
      }
      return data;
    },
    [createGroup, navigateToCompilationEditor],
  );

  return { copy, copying: loading };
}
