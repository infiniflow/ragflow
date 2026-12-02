import { fireEvent, render, screen } from '@testing-library/react';
import { Templates } from './index';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('./compilation-view', () => ({
  CompilationView: () => <div>Compilation view</div>,
}));

jest.mock('./workflow-view', () => ({
  WorkflowView: () => <div>Workflow view</div>,
}));

jest.mock('./pipeline-view', () => ({
  PipelineView: () => <div>Pipeline view</div>,
}));

describe('Templates', () => {
  it('loads Compilation by default and mounts only the selected view', () => {
    render(<Templates />);

    expect(screen.getByText('Compilation view')).toBeInTheDocument();
    expect(screen.queryByText('Workflow view')).toBeNull();
    expect(screen.queryByText('Pipeline view')).toBeNull();

    const [compilationTab, pipelineTab, workflowTab] = [
      'flow.tabList.compilationOperator',
      'flow.tabList.ingestionPipeline',
      'flow.tabList.workflow',
    ].map((name) => screen.getByRole('radio', { name }));
    expect(compilationTab.compareDocumentPosition(pipelineTab)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(pipelineTab.compareDocumentPosition(workflowTab)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );

    fireEvent.click(
      screen.getByRole('radio', { name: 'flow.tabList.workflow' }),
    );
    expect(screen.getByText('Workflow view')).toBeInTheDocument();
    expect(screen.queryByText('Compilation view')).toBeNull();

    fireEvent.click(
      screen.getByRole('radio', { name: 'flow.tabList.ingestionPipeline' }),
    );
    expect(screen.getByText('Pipeline view')).toBeInTheDocument();
    expect(screen.queryByText('Workflow view')).toBeNull();
  });
});
