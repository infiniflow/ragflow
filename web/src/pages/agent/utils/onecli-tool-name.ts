import { embeddedToolName } from './perplexity-tool-name';
import { agentToolFunctionName, goAgentToolNames } from './tinyfish-tool-name';

// The backend registers the OneCLI tool as `onecli` with the canvas alias
// `oneclirequest`; the model-facing name is `onecli_request`.
export function isOneCLIOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['onecli', 'oneclirequest'].includes(
      value.trim().replace(/_/g, '').toLowerCase(),
    )
  );
}

// Mirrors agentToolObject + BuildByName, like isTinyFishToolRecord: the
// component name decides when it names OneCLI or another tool the Go registry
// builds; any other component name falls back to the function name.
export function isOneCLIToolRecord(tool: unknown): boolean {
  const componentName = embeddedToolName(tool);
  if (isOneCLIOperator(componentName)) {
    return true;
  }
  if (componentName && goAgentToolNames.has(componentName.toLowerCase())) {
    return false;
  }
  return isOneCLIOperator(agentToolFunctionName(tool));
}
