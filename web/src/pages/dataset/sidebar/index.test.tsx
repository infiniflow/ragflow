import { fireEvent, render, screen } from '@testing-library/react';
import {
  MemoryRouter,
  Route,
  Routes as RouterRoutes,
  useLocation,
} from 'react-router';
import { DatasetSidebar } from './index';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/components/truncated-text', () => ({
  TruncatedText: ({ children }: { children: React.ReactNode }) => children,
}));

const Dataset = { name: 'wiki-2333' } as never;

function DatasetSidebarContent({
  onMenuSelect,
  onCollapse,
}: {
  onMenuSelect: jest.Mock;
  onCollapse: jest.Mock;
}) {
  const location = useLocation();

  return (
    <>
      <DatasetSidebar
        dataset={Dataset}
        onCollapse={onCollapse}
        onMenuSelect={onMenuSelect}
      />
      <output data-testid="location-state">
        {JSON.stringify(location.state)}
      </output>
    </>
  );
}

function renderSidebar(
  onMenuSelect: jest.Mock,
  onCollapse: jest.Mock,
  fromDatasetList = false,
) {
  return render(
    <MemoryRouter
      initialEntries={[
        {
          pathname: '/dataset/files/dataset-1',
          state: fromDatasetList ? { listReturnTo: '/datasets' } : null,
        },
      ]}
    >
      <RouterRoutes>
        <Route
          path="/dataset/:section/:id"
          element={
            <DatasetSidebarContent
              onCollapse={onCollapse}
              onMenuSelect={onMenuSelect}
            />
          }
        />
        <Route path="/datasets" element={<div>Dataset list</div>} />
      </RouterRoutes>
    </MemoryRouter>,
  );
}

describe('DatasetSidebar', () => {
  it.each([
    'knowledgeDetails.subbarFiles',
    'knowledgeDetails.testing',
    'knowledgeDetails.overview',
    'knowledgeDetails.configuration',
    'Artifacts',
  ])('notifies when the %s menu item is selected', (label) => {
    const onMenuSelect = jest.fn();
    const onCollapse = jest.fn();
    renderSidebar(onMenuSelect, onCollapse);

    fireEvent.click(screen.getByRole('link', { name: label }));

    expect(onMenuSelect).toHaveBeenCalledTimes(1);
    expect(onCollapse).not.toHaveBeenCalled();
  });

  it('does not show a back button when opened outside the dataset list', () => {
    renderSidebar(jest.fn(), jest.fn());

    expect(
      screen.queryByRole('button', { name: 'common.back' }),
    ).not.toBeInTheDocument();
  });

  it('returns to the dataset list when opened from it', () => {
    renderSidebar(jest.fn(), jest.fn(), true);

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Dataset list')).toBeInTheDocument();
  });

  it('preserves the dataset list origin when switching sections', () => {
    renderSidebar(jest.fn(), jest.fn(), true);

    fireEvent.click(
      screen.getByRole('link', { name: 'knowledgeDetails.configuration' }),
    );

    expect(screen.getByTestId('location-state')).toHaveTextContent(
      JSON.stringify({ listReturnTo: '/datasets' }),
    );
    expect(
      screen.getByRole('button', { name: 'common.back' }),
    ).toBeInTheDocument();
  });
});
