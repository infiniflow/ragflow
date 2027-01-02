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

import { Operator } from '@/constants/agent';
import { toolFormComponentName } from './octen-tool-name';

describe('toolFormComponentName', () => {
  it.each(['OctenSearch', 'octen', 'octensearch', 'octen_search'])(
    'maps %s to the Octen operator',
    (name) => {
      expect(toolFormComponentName(name)).toBe(Operator.OctenSearch);
    },
  );

  it.each([
    'TinyFishSearch',
    'tinyfish',
    'tinyfishsearch',
    ' tinyfish_search ',
  ])('maps %s to the TinyFish operator', (name) => {
    expect(toolFormComponentName(name)).toBe(Operator.TinyFishSearch);
  });

  it.each(['ExaSearch', 'exa', 'exasearch', ' exa_search '])(
    'maps %s to the Exa operator',
    (name) => expect(toolFormComponentName(name)).toBe(Operator.ExaSearch),
  );

  it.each(['ScrapeDoExtract', 'scrapedo_extract', ' scrapedoextract '])(
    'maps %s to the Scrape.do operator',
    (name) =>
      expect(toolFormComponentName(name)).toBe(Operator.ScrapeDoExtract),
  );

  it.each([
    'GainflowSearch',
    'gainflow',
    'gainflowsearch',
    ' gainflow_search ',
  ])('maps %s to the Gainflow operator', (name) =>
    expect(toolFormComponentName(name)).toBe(Operator.GainflowSearch),
  );

  it.each(['SerpWizSearch', 'serpwiz', 'serpwizsearch', ' serpwiz_search '])(
    'maps %s to the SerpWiz operator',
    (name) => expect(toolFormComponentName(name)).toBe(Operator.SerpWizSearch),
  );

  it.each(['AutomatioSearch', 'automatio', ' automatio_search '])(
    'maps %s to the Automatio operator',
    (name) =>
      expect(toolFormComponentName(name)).toBe(Operator.AutomatioSearch),
  );

  it.each(['ContextDevExtract', 'contextdev_extract', ' contextdevextract '])(
    'maps %s to the Context.dev extract form',
    (name) =>
      expect(toolFormComponentName(name)).toBe(Operator.ContextDevExtract),
  );

  it('leaves other tool names unchanged', () => {
    expect(toolFormComponentName('TavilySearch')).toBe('TavilySearch');
    expect(toolFormComponentName(undefined)).toBeUndefined();
  });
});
