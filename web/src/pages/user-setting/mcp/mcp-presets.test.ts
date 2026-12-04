import { ServerType } from './edit-mcp-form';
import {
  getMcpServerPreset,
  McpServerPresetOptions,
  McpServerPresets,
} from './mcp-presets';

it('gives every preset a unique id and form-valid values', () => {
  const ids = McpServerPresets.map((x) => x.id);
  expect(new Set(ids).size).toBe(ids.length);

  for (const preset of McpServerPresets) {
    expect(preset.name).toMatch(/^[a-zA-Z0-9_-]{1,64}$/);
    expect(new URL(preset.url).protocol).toBe('https:');
    expect(Object.values(ServerType)).toContain(preset.server_type);
  }
});

it('offers each preset in the select and finds it by id', () => {
  expect(McpServerPresetOptions.map((x) => x.value)).toEqual(
    McpServerPresets.map((x) => x.id),
  );
  expect(getMcpServerPreset('aimlapi')).toMatchObject({
    url: 'https://mcp.aimlapi.com/mcp',
    server_type: ServerType.StreamableHttp,
  });
  expect(getMcpServerPreset('unknown')).toBeUndefined();
});
