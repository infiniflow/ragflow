import { z } from 'zod';

export const additionalParserSetupOptions = z.object({});

export function pickAdditionalParserSetupParams(_setup: {
  fileFormat?: string | null;
  parse_method?: string;
}): Record<string, unknown> {
  void _setup;
  return {};
}
