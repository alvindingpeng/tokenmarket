import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const cardSource = readFileSync(resolve(import.meta.dirname, 'Card.tsx'), 'utf8');
const cardCode = cardSource.replace(/\/\*[\s\S]*?\*\/|\/\/.*$/gm, '');

describe('channel Card modal view switching', () => {
    it('never wraps AnimatePresence inside Suspense or overlays stats/form with absolute inset-0', () => {
        // Putting Suspense outside AnimatePresence lets a lazy chunk suspend mid-exit,
        // leaving stats and form stuck overlapping at absolute inset-0.
        expect(cardCode).not.toContain('AnimatePresence');
        expect(cardCode).not.toContain('absolute inset-0');
        expect(cardCode).toContain('disableLayoutAnimation');
    });

    it('isolates Suspense inside each mutually exclusive branch (form and stats)', () => {
        const suspenseCount = (cardSource.match(/<Suspense\b/g) ?? []).length;
        expect(suspenseCount).toBe(2);

        const ternaryStart = cardSource.indexOf('{openInEditing ? (');
        expect(ternaryStart).toBeGreaterThan(-1);
        const body = cardSource.slice(ternaryStart);
        expect(body.indexOf('<ChannelForm')).toBeGreaterThan(body.indexOf('<Suspense'));
        const statsBranchStart = body.indexOf(') : (');
        expect(statsBranchStart).toBeGreaterThan(-1);
        const statsBody = body.slice(statsBranchStart);
        expect(statsBody.indexOf('<ChannelStats')).toBeGreaterThan(statsBody.indexOf('<Suspense'));
    });
});
