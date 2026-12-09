/**
 * The shared transform calls this in every build; with no extra Extractor
 * sub-tasks here it contributes nothing on top of the shared params.
 */
export const extraExtractorParams: (
  raw: Record<string, any>,
) => Record<string, any> = () => ({});

export const applyExtractorDefinition: (
  values: Record<string, any>,
  definition?: Record<string, any>,
  builtinParserId?: string,
) => Record<string, any> = (values) => values;

export const isExclusiveExtractor: (
  params?: Record<string, any>,
) => boolean = () => false;
