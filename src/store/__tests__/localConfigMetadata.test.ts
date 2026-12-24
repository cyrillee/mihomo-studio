import { beforeEach, describe, expect, it } from 'vitest';
import yaml from 'js-yaml';
import { MihomoExporter } from '../../core/exporters/mihomo';
import { MihomoYAMLImporter } from '../../core/importers/mihomo';
import { sanitizeLocalConfigName, useCloudStore } from '../cloudStore';
import { useIRStore } from '../irStore';

describe('NAS local draft configuration name metadata', () => {
  beforeEach(() => {
    useIRStore.getState().resetIR();
    useCloudStore.getState().clearDocument();
  });

  it('sanitizes control characters, extra whitespace, and bounds length to 80 chars', () => {
    expect(sanitizeLocalConfigName('  家庭\n主力\t配置  ')).toBe('家庭 主力 配置');
    const long = '旗'.repeat(120);
    expect(Array.from(sanitizeLocalConfigName(long))).toHaveLength(80);
    expect(sanitizeLocalConfigName('   ')).toBe('');
  });

  it('stores custom config name as draft metadata only without altering exported YAML', async () => {
    const sampleYaml = `mixed-port: 7890
mode: rule
proxies:
  - name: "🇭🇰 HK-01"
    type: ss
    server: hk.example.test
    port: 8388
    cipher: aes-128-gcm
    password: DUMMY_PASSWORD
proxy-groups:
  - name: PROXY
    type: select
    proxies:
      - "🇭🇰 HK-01"
      - DIRECT
rules:
  - MATCH,PROXY
`;
    const importer = new MihomoYAMLImporter();
    const imported = await importer.import(sampleYaml);
    expect(imported.success).toBe(true);
    useIRStore.getState().importIR(imported.ir!);
    useCloudStore.getState().markLocalSynced('家庭主力配置');

    const exporter = new MihomoExporter();
    const yamlBeforeRename = exporter.export(useIRStore.getState().ir);

    // Edit title metadata only
    useCloudStore.getState().setLocalName('公司切换配置');
    expect(useCloudStore.getState().currentName).toBe('公司切换配置');
    expect(useCloudStore.getState().dirty).toBe(true);

    // Exported YAML MUST be byte-for-byte identical and contain zero metadata name fields
    const yamlAfterRename = exporter.export(useIRStore.getState().ir);
    expect(yamlAfterRename).toBe(yamlBeforeRename);
    expect(yamlAfterRename).not.toContain('公司切换配置');
    const parsed = yaml.load(yamlAfterRename) as Record<string, unknown>;
    expect(parsed.name).toBeUndefined();
    expect(parsed.title).toBeUndefined();

    // Syncing clears dirty while preserving the custom name
    useCloudStore.getState().markLocalSynced('公司切换配置');
    expect(useCloudStore.getState().dirty).toBe(false);
    expect(useCloudStore.getState().currentName).toBe('公司切换配置');
  });
});
