import { describe, expect, it } from 'vitest';
import { Protocol } from '@/api/channel';
import { buildLogCurl } from './curl';

describe('buildLogCurl', () => {
    it('builds OpenAI chat completions curl with body', () => {
        const out = buildLogCurl({
            origin: 'https://tt.xjj.se/',
            protocol: Protocol.OpenAIChatCompletion,
            body: '{"model":"gpt-4o","messages":[{"role":"user","content":"it\'s fine"}]}',
        });
        expect(out).toContain("'https://tt.xjj.se/v1/chat/completions'");
        expect(out).toContain("Authorization: Bearer <YOUR_API_KEY>");
        expect(out).toContain("it'\\''s fine");
    });

    it('builds Anthropic messages curl with x-api-key and anthropic-version', () => {
        const out = buildLogCurl({
            origin: 'https://tt.xjj.se',
            protocol: Protocol.AnthropicMessage,
            model: 'claude-sonnet-4-5',
        });
        expect(out).toContain("'https://tt.xjj.se/v1/messages'");
        expect(out).toContain("x-api-key: <YOUR_API_KEY>");
        expect(out).toContain("anthropic-version: 2023-06-01");
        expect(out).toContain("claude-sonnet-4-5");
    });

    it('maps embedding and audio protocols to their endpoints', () => {
        expect(buildLogCurl({ origin: 'https://tt.xjj.se', protocol: Protocol.OpenAIEmbedding })).toContain('/v1/embeddings');
        expect(buildLogCurl({ origin: 'https://tt.xjj.se', protocol: Protocol.OpenAIAudio })).toContain('/v1/audio/speech');
    });
});
