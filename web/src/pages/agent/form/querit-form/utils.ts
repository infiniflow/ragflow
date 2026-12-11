import { z } from 'zod';

export const QueritTimeRangePattern =
  /^([dwmy][1-9][0-9]*|\d{4}-\d{2}-\d{2}to\d{4}-\d{2}-\d{2})$/;

const dynamicStringListSchema = z.array(
  z.object({
    value: z.string().trim().min(1),
  }),
);

function optionalNumber(value: unknown) {
  return value === '' || value == null ? undefined : Number(value);
}

export const QueritFormSchema = z.object({
  api_key: z.string(),
  query: z.string().trim().min(1),
  count: z.preprocess(
    optionalNumber,
    z.number().int().min(1).max(100).optional(),
  ),
  chunks_per_doc: z.preprocess(
    optionalNumber,
    z.number().int().min(1).max(3).optional(),
  ),
  site_include: dynamicStringListSchema,
  site_exclude: dynamicStringListSchema,
  time_range: z
    .string()
    .refine((value) => value === '' || QueritTimeRangePattern.test(value)),
  country_include: dynamicStringListSchema,
  language_include: dynamicStringListSchema,
});

const draftStringListSchema = z.array(
  z.object({
    value: z
      .string()
      .transform((value) => (value.trim() ? value.trim() : value)),
  }),
);

export const QueritDraftFormSchema = QueritFormSchema.extend({
  site_include: draftStringListSchema,
  site_exclude: draftStringListSchema,
  country_include: draftStringListSchema,
  language_include: draftStringListSchema,
});

type QueritFormRecord = Record<string, any>;

function toObjectArray(values: unknown) {
  return Array.isArray(values) ? values.map((value) => ({ value })) : [];
}

function toStringArray(values: unknown) {
  return Array.isArray(values)
    ? values.map((item) => item?.value as string)
    : [];
}

export function deserializeQueritFormValues(values: QueritFormRecord) {
  return {
    ...values,
    site_include: toObjectArray(values.site_include),
    site_exclude: toObjectArray(values.site_exclude),
    country_include: toObjectArray(values.country_include),
    language_include: toObjectArray(values.language_include),
  };
}

export function serializeQueritFormValues(values: QueritFormRecord) {
  return {
    ...values,
    count: optionalNumber(values.count),
    chunks_per_doc: optionalNumber(values.chunks_per_doc),
    site_include: toStringArray(values.site_include),
    site_exclude: toStringArray(values.site_exclude),
    country_include: toStringArray(values.country_include),
    language_include: toStringArray(values.language_include),
  };
}

export function validateQueritFormValuesForPersistence(
  values: QueritFormRecord,
) {
  const result = QueritDraftFormSchema.safeParse(values);
  if (!result.success) {
    return undefined;
  }

  return serializeQueritFormValues({
    ...values,
    ...result.data,
  });
}
