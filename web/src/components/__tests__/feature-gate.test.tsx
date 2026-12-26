import { render, screen } from '@testing-library/react';
import { FeatureGate } from '../feature-gate';

const mockUseFeatureFlags = jest.fn();

jest.mock('@/hooks/use-system-request', () => ({
  useFeatureFlags: () => mockUseFeatureFlags(),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}));

describe('FeatureGate', () => {
  beforeEach(() => {
    mockUseFeatureFlags.mockReset();
  });

  it('renders nothing while system config is loading so children do not mount or fetch', () => {
    mockUseFeatureFlags.mockReturnValue({
      loading: true,
      chatChannelsEnabled: false,
      dataSourceSyncEnabled: false,
    });

    const { container } = render(
      <FeatureGate feature="dataSourceSync">
        <div>Data source content</div>
      </FeatureGate>,
    );

    expect(container).toBeEmptyDOMElement();
    expect(screen.queryByText('Data source content')).not.toBeInTheDocument();
  });

  it('renders children when the feature is enabled', () => {
    mockUseFeatureFlags.mockReturnValue({
      loading: false,
      chatChannelsEnabled: true,
      dataSourceSyncEnabled: true,
    });

    render(
      <FeatureGate feature="chatChannels">
        <div>Chat channels content</div>
      </FeatureGate>,
    );

    expect(screen.getByText('Chat channels content')).toBeInTheDocument();
  });

  it('explains that chat channels are disabled when turned off', () => {
    mockUseFeatureFlags.mockReturnValue({
      loading: false,
      chatChannelsEnabled: false,
      dataSourceSyncEnabled: true,
    });

    render(
      <FeatureGate feature="chatChannels">
        <div>Chat channels content</div>
      </FeatureGate>,
    );

    expect(screen.queryByText('Chat channels content')).not.toBeInTheDocument();
    expect(
      screen.getByText('setting.chatChannelsDisabledTitle'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('setting.chatChannelsDisabledDescription'),
    ).toBeInTheDocument();
  });

  it('explains that data source sync is disabled when turned off', () => {
    mockUseFeatureFlags.mockReturnValue({
      loading: false,
      chatChannelsEnabled: true,
      dataSourceSyncEnabled: false,
    });

    render(
      <FeatureGate feature="dataSourceSync">
        <div>Data source content</div>
      </FeatureGate>,
    );

    expect(screen.queryByText('Data source content')).not.toBeInTheDocument();
    expect(
      screen.getByText('setting.dataSourceSyncDisabledTitle'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('setting.dataSourceSyncDisabledDescription'),
    ).toBeInTheDocument();
  });
});
