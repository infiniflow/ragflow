/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { FormContainer } from '@/components/form-container';
import { Form } from '@/components/ui/form';
import { memo } from 'react';
import { initialAutomatioSearchValues } from '../../../constant';
import {
  AutomatioWidgets,
  useAutomatioFormPartialSchema,
} from '../../automatio-form';
import { FormWrapper } from '../../components/form-wrapper';
import { useStandardToolForm } from '../use-tool-form';

function AutomatioToolForm() {
  const partialSchema = useAutomatioFormPartialSchema();
  const form = useStandardToolForm({
    partialSchema,
    defaultTopN: initialAutomatioSearchValues.top_n,
    validateOnChange: true,
  });

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <AutomatioWidgets></AutomatioWidgets>
        </FormContainer>
      </FormWrapper>
    </Form>
  );
}

export default memo(AutomatioToolForm);
