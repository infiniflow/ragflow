import { Operator } from '@/constants/agent';
import { embeddedToolName } from './perplexity-tool-name';

// The backend registers the TinyFish tool as `tinyfish` with the canvas alias
// `tinyfishsearch`; the model-facing name is `tinyfish_search`.
export function isTinyFishOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['tinyfish', 'tinyfishsearch'].includes(
      value.trim().replace(/_/g, '').toLowerCase(),
    )
  );
}

const knownOperators = new Set(
  Object.values(Operator).map((x) => String(x).replace(/_/g, '').toLowerCase()),
);

function isKnownOperator(value: string) {
  return knownOperators.has(value.trim().replace(/_/g, '').toLowerCase());
}

export function agentToolFunctionName(tool: unknown): string | undefined {
  if (!tool || typeof tool !== 'object') {
    return undefined;
  }
  const record = tool as Record<string, unknown>;
  const params = record.params as Record<string, unknown> | undefined;
  for (const candidate of [record.function_name, params?.function_name]) {
    if (typeof candidate === 'string' && candidate.trim()) {
      return candidate.trim();
    }
  }
  return undefined;
}

// Mirrors agentToolObject + BuildByName: the component name decides when it
// names TinyFish or another known component; an unknown component name falls
// back to the function name, which then builds the TinyFish tool.
export function isTinyFishToolRecord(tool: unknown): boolean {
  const componentName = embeddedToolName(tool);
  if (isTinyFishOperator(componentName)) {
    return true;
  }
  if (componentName && isKnownOperator(componentName)) {
    return false;
  }
  return isTinyFishOperator(agentToolFunctionName(tool));
}
