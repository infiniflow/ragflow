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

import '@/locales/config';
import { TooltipProvider } from '@/components/ui/tooltip';
import { TemplateCardLayout } from '@/constants/template-card';
import { fireEvent, render, screen } from '@testing-library/react';
import { TemplateCard } from './template-card';

describe('TemplateCard', () => {
  it('anchors Use to the card bottom when the description is missing', () => {
    render(
      <TooltipProvider>
        <TemplateCard
          name="Template without description"
          onUse={jest.fn()}
          layout={TemplateCardLayout.FooterAction}
        />
      </TooltipProvider>,
    );

    const useButtonContainer = screen.getByRole('button', {
      name: 'Use',
    }).parentElement;
    expect(useButtonContainer).toHaveClass('absolute', 'bottom-4');
    expect(useButtonContainer?.closest('article')).toHaveClass('relative');
  });

  it('clamps descriptions to three lines and shows overflow in a tooltip', async () => {
    const description =
      'A long template description that should use at most three lines and remain available in a tooltip.';
    render(
      <TooltipProvider>
        <TemplateCard
          name="Template"
          description={description}
          onUse={jest.fn()}
          layout={TemplateCardLayout.FooterAction}
        />
      </TooltipProvider>,
    );

    const descriptionElement = screen.getByText(description);
    expect(descriptionElement).toHaveClass('line-clamp-3');
    expect(descriptionElement).not.toHaveClass('min-h-18');

    const useButton = screen.getByRole('button', { name: 'Use' });
    expect(useButton).toHaveClass('h-8', 'w-28');

    const useButtonContainer = useButton.parentElement;
    expect(useButtonContainer).toHaveClass(
      'absolute',
      'bottom-4',
      'pointer-events-none',
    );
    expect(useButtonContainer?.closest('article')).toHaveClass('relative');
    expect(useButtonContainer).not.toHaveClass('pt-3');

    Object.defineProperty(descriptionElement, 'scrollHeight', {
      configurable: true,
      value: 160,
    });
    Object.defineProperty(descriptionElement, 'clientHeight', {
      configurable: true,
      value: 60,
    });
    fireEvent.focus(descriptionElement);

    expect(await screen.findByRole('tooltip')).toHaveTextContent(description);
  });
});
