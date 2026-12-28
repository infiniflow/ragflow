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

import { memo } from 'react';
import {
  SearchApiTimePeriod,
  initialSerpWizSearchValues,
} from '../../constant';
import { INextOperatorForm } from '../../interface';
import { withTopNDefault } from '../../utils/top-n-default';
import {
  GoogleSearchProviderFormConfig,
  GoogleSearchProviderNodeForm,
  useGoogleSearchProviderPartialSchema,
} from '../components/google-search-provider-form';

export const SerpWizFormConfig: GoogleSearchProviderFormConfig = {
  apiKeyTipKey: 'serpWizApiKeyTip',
  timePeriodLabelKey: 'serpWizTimePeriod',
  timePeriodTipKey: 'serpWizTimePeriodTip',
  timePeriodOptionKeys: {
    [SearchApiTimePeriod.Any]: 'serpWizTimePeriodAny',
    [SearchApiTimePeriod.LastHour]: 'serpWizTimePeriodHour',
    [SearchApiTimePeriod.LastDay]: 'serpWizTimePeriodDay',
    [SearchApiTimePeriod.LastWeek]: 'serpWizTimePeriodWeek',
    [SearchApiTimePeriod.LastMonth]: 'serpWizTimePeriodMonth',
    [SearchApiTimePeriod.LastYear]: 'serpWizTimePeriodYear',
  },
  initialValues: initialSerpWizSearchValues,
  requireApiKey: true,
};

export function useSerpWizFormPartialSchema() {
  return useGoogleSearchProviderPartialSchema(true);
}

export function withSerpWizTopNDefault<T extends Record<string, any>>(
  values: T,
): T {
  return withTopNDefault(values, initialSerpWizSearchValues.top_n);
}

function SerpWizForm(props: INextOperatorForm) {
  return <GoogleSearchProviderNodeForm {...props} config={SerpWizFormConfig} />;
}

export default memo(SerpWizForm);
