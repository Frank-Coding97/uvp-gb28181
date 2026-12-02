import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import test from 'node:test';

const readme = readFileSync(new URL('../README.md', import.meta.url), 'utf8');
const opening = readme.split('## ')[0];
const facts = readme.split('## 产品信息\n')[1]?.split(/\n## /)[0] || '';

test('README 开头明确产品品类、标准版本和技术栈', () => {
  assert.match(opening, /<h1[^>]*>UVP-GB28181[^<]*开源国标28181视频接入平台<\/h1>/);
  for (const text of ['Go（Golang）', 'Vue 3', 'ZLMediaKit', 'GB/T 28181-2016', 'GB/T 28181-2022', 'MIT']) {
    assert.ok(opening.includes(text), `开头缺少 ${text}`);
  }
});

test('产品信息提供部署条件与设备互通边界', () => {
  assert.ok(facts, '缺少可独立阅读的产品信息表');
  for (const text of ['Linux', 'Windows', 'Docker Compose', 'host', '信令', '媒体', '设备', '固件', '版本']) {
    assert.ok(facts.includes(text), `产品信息缺少 ${text}`);
  }
});

test('产品信息引用可核验的仓库文件', () => {
  const targets = [...facts.matchAll(/\[[^\]]+\]\(([^)]+)\)/g)].map((match) => match[1]);
  assert.ok(targets.includes('LICENSE'), '许可证应链接到真实许可文件');
  assert.ok(targets.includes('deploy/standalone/README.md'), '应提供 Linux 部署依据');
  assert.ok(targets.includes('deploy/standalone-windows/README.md'), '应提供 Windows 部署依据');
  for (const target of targets.filter((target) => !/^https?:/.test(target))) {
    assert.ok(existsSync(new URL(`../${target.split('#')[0]}`, import.meta.url)), `失效链接 ${target}`);
  }
});

test('README 直接展示联系与支持二维码', () => {
  const contact = readme.split('## 联系我\n')[1] || '';
  assert.ok(contact, '缺少联系我章节');
  assert.doesNotMatch(contact, /\]\(SUPPORT\.md\)|<details\b/, '联系信息应直接展示');
  for (const target of ['docs/contact/wechat-card.jpg', 'docs/contact/wechat-pay.jpg', 'docs/contact/alipay-pay.jpg']) {
    assert.ok(contact.includes('src="' + target + '"'), '缺少直接展示的图片 ' + target);
    assert.ok(existsSync(new URL('../' + target, import.meta.url)), '联系图片不存在 ' + target);
  }
});
