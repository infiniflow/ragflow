import fs from 'fs';
import path from 'path';
import { ServerType } from './edit-mcp-form';
import { getMcpServerPreset, McpServerPresets } from './mcp-presets';

it('gives every preset a unique id and form-valid values', () => {
  const ids = McpServerPresets.map((x) => x.id);
  expect(new Set(ids).size).toBe(ids.length);

  for (const preset of McpServerPresets) {
    expect(preset.name).toMatch(/^[a-zA-Z0-9_-]{1,64}$/);
    expect(new URL(preset.url).protocol).toBe('https:');
    expect(Object.values(ServerType)).toContain(preset.server_type);
  }
});

it('points every preset icon at an existing SVG', () => {
  for (const { icon } of McpServerPresets) {
    if (icon) {
      const file = path.join(process.cwd(), 'src/assets/svg', `${icon}.svg`);
      expect(fs.existsSync(file)).toBe(true);
    }
  }
});

it('finds a preset by id', () => {
  expect(getMcpServerPreset('aimlapi')).toMatchObject({
    url: 'https://mcp.aimlapi.com/mcp',
    server_type: ServerType.StreamableHttp,
  });
  expect(getMcpServerPreset('unknown')).toBeUndefined();
});
