import { fireEvent, render, screen } from '@testing-library/react';
import NumberInput from './number-input';

describe('NumberInput integer mode', () => {
  it('does not propagate a pasted fractional value', () => {
    const onChange = jest.fn();
    render(<NumberInput value={3} onChange={onChange} integer />);

    fireEvent.change(screen.getByRole('spinbutton'), {
      target: { value: '3.5' },
    });

    expect(onChange).not.toHaveBeenCalled();
  });

  it('propagates an integer value', () => {
    const onChange = jest.fn();
    render(<NumberInput value={3} onChange={onChange} integer />);

    fireEvent.change(screen.getByRole('spinbutton'), {
      target: { value: '4' },
    });

    expect(onChange).toHaveBeenCalledWith(4);
  });

  it('allows fractional values when integer mode is disabled', () => {
    const onChange = jest.fn();
    render(<NumberInput value={1} onChange={onChange} />);

    fireEvent.change(screen.getByRole('spinbutton'), {
      target: { value: '0.5' },
    });

    expect(onChange).toHaveBeenCalledWith(0.5);
  });
});
