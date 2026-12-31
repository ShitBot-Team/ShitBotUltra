import test from 'node:test';
import assert from 'node:assert/strict';
import { compatLabel, compatTone, nodeVersionSummary } from '../src/utils/compatibility.ts';
import { eventLabel, eventLevel, eventLevelLabel, eventLevelTone, eventSummary } from '../src/utils/events.ts';
import { duration, formatVersion, safeLink } from '../src/utils/format.ts';

test('compatibility helpers format labels, tones, and version summaries', () => {
  assert.equal(compatLabel('latest'), '最新');
  assert.equal(compatLabel('compatible'), '兼容');
  assert.equal(compatLabel('outdated'), '可更新');
  assert.equal(compatLabel('ahead'), '较新（兼容）');
  assert.equal(compatLabel('incompatible'), '不适配 · 需更新');
  assert.equal(compatLabel(undefined), '未知');

  assert.equal(compatTone('latest'), 'success');
  assert.equal(compatTone('compatible'), 'accent');
  assert.equal(compatTone('outdated'), 'warning');
  assert.equal(compatTone('incompatible'), 'danger');
  assert.equal(compatTone(undefined), '');

  assert.equal(
    nodeVersionSummary({
      id: 'srv',
      network_id: 'main',
      server_id: 'srv',
      connected: true,
      mc_api_version: '0.2.0',
      adapter_version: '0.1.0',
      minecraft_version: '1.21.4',
      protocol_version: 1,
    }),
    'MC API 0.2.0 · 插件 0.1.0 · MC 1.21.4 · v1',
  );
  assert.equal(nodeVersionSummary({ id: 'srv', network_id: 'main', server_id: 'srv', connected: false, adapter_version: 'unknown' }), '—');
});

test('event helpers classify levels, labels, and summaries accurately', () => {
  assert.equal(eventLabel('node.incompatible'), '游戏节点版本不兼容');
  assert.equal(eventLevel('node.incompatible'), 'error');
  assert.equal(eventLevelLabel('error'), 'ERROR');
  assert.equal(eventLevelTone('error'), 'danger');

  assert.equal(eventLevel('node.outdated'), 'warn');
  assert.equal(eventLevelLabel('warn'), 'WARN');
  assert.equal(eventLevelTone('warn'), 'warning');

  assert.equal(eventLevel('config.saved', { restart_required: true }), 'warn');
  assert.equal(eventLevel('config.saved', { restart_required: false }), 'info');
  assert.equal(eventLevel('password.reset', { status: 'failed' }), 'error');
  assert.equal(eventLabel('password.reset', { status: 'failed' }), '玩家密码重置失败');

  const summary = eventSummary({
    type: 'node.incompatible',
    data: { node_id: 'survival', mc_api_version: '0.1.0', protocol_version: 1, compatibility: { message: 'update required' } },
  });
  assert.match(summary, /survival/);
  assert.match(summary, /0\.1\.0/);
  assert.match(summary, /update required/);
});

test('format helpers validate URLs and format durations/versions safely', () => {
  assert.equal(safeLink('https://github.com/ShitBot-Team/ShitBotUltra'), 'https://github.com/ShitBot-Team/ShitBotUltra');
  assert.equal(safeLink('javascript:alert(1)'), undefined);
  assert.equal(safeLink('data:text/html,boom'), undefined);
  assert.equal(safeLink('not a url'), undefined);

  assert.equal(formatVersion(''), '内置版本');
  assert.equal(formatVersion('0123456789abcdef0123456789abcdef'), '开发构建');
  assert.equal(formatVersion('v1.2.3'), 'v1.2.3');

  assert.equal(duration(300), '5 分钟');
  assert.equal(duration(7200), '2.0 小时');
});
