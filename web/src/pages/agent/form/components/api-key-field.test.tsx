import { Form } from '@/components/ui/form';
import { render, screen } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { ApiKeyField } from './api-key-field';

jest.mock('i18next', () => ({
  ...jest.requireActual('i18next'),
  t: (key: string) => key,
}));

function Harness({ required }: { required?: boolean }) {
  const form = useForm({ defaultValues: { api_key: '' } });
  return (
    <Form {...form}>
      <ApiKeyField placeholder="key" required={required} />
    </Form>
  );
}

describe('ApiKeyField', () => {
  it('exposes the required state on the input', () => {
    render(<Harness required />);
    expect(screen.getByPlaceholderText('key')).toHaveAttribute(
      'aria-required',
      'true',
    );
  });

  it('omits aria-required when the field is optional', () => {
    render(<Harness />);
    expect(screen.getByPlaceholderText('key')).not.toHaveAttribute(
      'aria-required',
    );
  });
});
