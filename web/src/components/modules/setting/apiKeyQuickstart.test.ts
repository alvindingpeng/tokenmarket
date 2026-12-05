import { describe, expect, it } from 'vitest';
import { buildQuickstartSnippet, QUICKSTART_TARGETS } from './apiKeyQuickstart';

describe('buildQuickstartSnippet', () => {
    it('normalizes trailing slash on origin across all 6 targets', () => {
        for (const target of QUICKSTART_TARGETS) {
            const snippet = buildQuickstartSnippet({
                target,
                origin: 'https://tt.xjj.se///',
                apiKey: 'sk-test-1234',
                model: 'gpt-4o',
            });
            expect(snippet.code).not.toContain('https://tt.xjj.se//');
            expect(snippet.code).toContain('sk-test-1234');
            expect(snippet.code).toContain('gpt-4o');
        }
    });

    it('uses placeholder when apiKey is omitted', () => {
        const snippet = buildQuickstartSnippet({
            target: 'curl',
            origin: 'https://tt.xjj.se',
        });
        expect(snippet.code).toContain('<YOUR_API_KEY>');
        expect(snippet.code).toContain('https://tt.xjj.se/v1/chat/completions');
    });

    it('generates expected Anthropic and OpenAI base URLs', () => {
        const claude = buildQuickstartSnippet({ target: 'claude_code', origin: 'https://tt.xjj.se', apiKey: 'sk-1' });
        expect(claude.code).toContain('ANTHROPIC_BASE_URL="https://tt.xjj.se"');
        expect(claude.code).toContain('ANTHROPIC_AUTH_TOKEN="sk-1"');

        const codex = buildQuickstartSnippet({ target: 'codex', origin: 'https://tt.xjj.se', apiKey: 'sk-1' });
        expect(codex.code).toContain('OPENAI_BASE_URL="https://tt.xjj.se/v1"');

        const sdk = buildQuickstartSnippet({ target: 'anthropic_sdk', origin: 'https://tt.xjj.se', apiKey: 'sk-1' });
        expect(sdk.code).toContain('base_url="https://tt.xjj.se"');

        const py = buildQuickstartSnippet({ target: 'openai_python', origin: 'https://tt.xjj.se', apiKey: 'sk-1' });
        expect(py.code).toContain('base_url="https://tt.xjj.se/v1"');
    });
});
