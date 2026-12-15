import { Form } from '@/components/ui/form';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { TagFeatureItem } from './index';
import {
  transformTagFeaturesArrayToObject,
  transformTagFeaturesObjectToArray,
} from './utils';

jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchKnowledgeBaseConfiguration: () => ({}),
  useFetchTagListByKnowledgeIds: () => ({
    list: [],
    setKnowledgeIds: jest.fn(),
  }),
}));
jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: () => null,
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

function TagForm({
  save,
}: {
  save: (weights: Record<string, number>) => void;
}) {
  const form = useForm({
    defaultValues: {
      tag_feas: transformTagFeaturesObjectToArray({ finance: 1 }),
    },
  });
  return (
    <Form {...form}>
      <form
        noValidate
        onSubmit={form.handleSubmit(({ tag_feas }) =>
          save(transformTagFeaturesArrayToObject(tag_feas)),
        )}
      >
        <TagFeatureItem />
        <button type="submit">Save</button>
      </form>
    </Form>
  );
}

it.each([0.25, 1, 4.75, 10])('submits weight %s unchanged', async (weight) => {
  const save = jest.fn();
  render(<TagForm save={save} />);
  const input = screen.getByRole('spinbutton');
  fireEvent.change(input, { target: { value: String(weight) } });
  expect(input).toBeValid();
  fireEvent.click(screen.getByText('Save'));
  await waitFor(() => expect(save).toHaveBeenCalledWith({ finance: weight }));
});

it.each([-1, 0, 10.1])('rejects weight %s', async (weight) => {
  const save = jest.fn();
  render(<TagForm save={save} />);
  const input = screen.getByRole('spinbutton');
  fireEvent.change(input, { target: { value: String(weight) } });
  fireEvent.click(screen.getByText('Save'));
  await waitFor(() => expect(input).toHaveAttribute('aria-invalid', 'true'));
  expect(save).not.toHaveBeenCalled();
});
