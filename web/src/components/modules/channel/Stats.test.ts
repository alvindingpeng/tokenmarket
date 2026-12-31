import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

describe('channel modal model list scrolling', () => {
    it('renders full scrollable model list instead of truncating to top 5 in Stats.tsx', () => {
        const src = readFileSync(resolve(__dirname, 'Stats.tsx'), 'utf-8');
        expect(src).not.toContain('modelStats.slice(0, 5)');
        expect(src).toContain('visibleModels.map');
        expect(src).toMatch(/<ul[^>]*overflow-y-auto/);
    });

    it('uses a non-scrolling flex column wrapper for grants step in Form.tsx', () => {
        const src = readFileSync(resolve(__dirname, 'Form.tsx'), 'utf-8');
        expect(src).toContain("step === 'grants' ? 'flex-1 min-h-0 flex flex-col overflow-hidden p-1'");
    });
});
