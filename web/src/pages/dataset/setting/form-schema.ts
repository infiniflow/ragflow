import { validateParserSelection } from '@/components/pipeline-operator-tabs/parser-config-validation';
import type { DSLComponents } from '@/interfaces/database/agent';
import { DESCRIPTION_MAX_LENGTH } from '@/constants/common';
import { ParseType } from '@/constants/knowledge';
import { t } from 'i18next';
import { z } from 'zod';

export const buildFormSchema = (
  parserOptionMissing: boolean,
  components?: DSLComponents,
) =>
  z
    .object({
      parse_type: z.nativeEnum(ParseType).optional(),
      pipeline_id: z.string().optional(),
      // Pinned dataflow canvas version (design section 5/C2). Empty means
      // track the canvas latest version.
      pipeline_version_id: z.string().optional(),
      name: z.string().min(1, {
        message: 'Username must be at least 2 characters.',
      }),
      description: z
        .string()
        .max(DESCRIPTION_MAX_LENGTH, {
          message: t('common.descriptionMaxLength', {
            max: DESCRIPTION_MAX_LENGTH,
          }),
        })
        .optional(),
      parser_id: z.string().optional(),
      avatar: z.any().nullish(),
      permission: z.string().optional(),
      language: z.string().optional(),
      embedding_model: z.string(),
      pagerank: z.number(),
      parser_config: z.record(z.string(), z.any()).optional(),
      connectors: z
        .array(
          z.object({
            id: z.string().optional(),
            name: z.string().optional(),
            source: z.string().optional(),
            ststus: z.string().optional(),
            auto_parse: z.string().optional(),
          }),
        )
        .optional(),
    })
    .transform((data, ctx) =>
      validateParserSelection(data, ctx, t, parserOptionMissing, components),
    );

export type DatasetSettingFormValues = z.infer<
  ReturnType<typeof buildFormSchema>
>;
