import { buildSelectOptions } from '@/utils/component-util';
import { buildOptions } from '@/utils/form';
import { InputMode, TypesWithArray } from '../constant';

export function getArrayElementType(type: string) {
  return typeof type === 'string' ? (type.match(/<([^>]+)>/)?.at(1) ?? '') : '';
}

export function buildConversationVariableSelectOptions() {
  return buildSelectOptions(Object.values(TypesWithArray));
}

export const InputModeOptions = buildOptions(InputMode);
