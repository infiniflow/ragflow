import type { Control } from 'react-hook-form';

/**
 * The shared extractor form mounts this slot in every build; without an
 * extra extraction mode registered here there is nothing to render and no
 * group is hidden.
 */
export const ExtractorResumeField: (props: {
  fixed?: boolean;
  enabled: boolean;
}) => null = () => null;

export const useExtractorResumeExclusive: (
  control: Control<any>,
) => boolean = () => false;
