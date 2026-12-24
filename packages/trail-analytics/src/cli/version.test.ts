// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { needsInstall, VERSION, installSpec } from './version';

describe('version', () => {
  it('needsInstall compares with the running version', () => {
    expect(needsInstall('^0.2.0', '0.3.0')).toBe(true);
    expect(needsInstall('^0.3.0', '0.3.0')).toBe(false);
    expect(needsInstall('workspace:*', '0.3.0')).toBe(false);
    expect(needsInstall('file:../x', '0.3.0')).toBe(false);
    expect(needsInstall('link:../x', '0.3.0')).toBe(false);
    for (const own of ['workspace:^0.2.0', 'file:../trail-analytics-0.2.0.tgz', 'github:me/trail-analytics#v0.2.0', 'me/trail-analytics#v0.2.0', 'npm:@me/trail@0.2.0']) expect(needsInstall(own, '0.3.0'), own).toBe(false);
    expect(needsInstall(undefined, '0.3.0')).toBe(true);
    expect(needsInstall('^1.0.0', '0.3.0')).toBe(false);
    // A project on ^0.3.0 may have 0.3.0 locked, without what this init writes code for.
    expect(needsInstall('^0.3.0', '0.3.1')).toBe(true);
    expect(needsInstall('^0.3.2', '0.3.1')).toBe(false);
    expect(needsInstall('^0.4.0', '0.3.1')).toBe(false);
    expect(needsInstall('0.3', '0.3.1')).toBe(false);
    expect(needsInstall('latest', '0.3.1')).toBe(false);
  });
  it('installSpec derives from the package version', () => {
    expect(installSpec()).toBe(`trail-analytics@^${VERSION}`);
    expect(VERSION).toBe('0.3.1');
  });
});
