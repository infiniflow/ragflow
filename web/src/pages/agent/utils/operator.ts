import {
  NoCopyOperatorsList,
  NoDebugOperatorsList,
  Operator,
} from '../constant';

export const generateSwitchHandleText = (idx: number) => {
  return `Case ${idx + 1}`;
};

export const getOperatorIndex = (handleTitle: string) => {
  return handleTitle.split(' ').at(-1);
};

export const needsSingleStepDebugging = (label: string) => {
  return !NoDebugOperatorsList.some((x) => (label as Operator) === x);
};

export function showCopyIcon(label: string) {
  return !NoCopyOperatorsList.some((x) => (label as Operator) === x);
}
