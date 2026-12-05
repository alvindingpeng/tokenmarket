import { Protocol } from '@/api/channel';

function endpointPathForProtocol(protocol: number): string {
    switch (protocol) {
        case Protocol.OpenAIResponse:
            return '/v1/responses';
        case Protocol.AnthropicMessage:
            return '/v1/messages';
        case Protocol.OpenAIImage:
            return '/v1/images/generations';
        case Protocol.OpenAIVideo:
            return '/v1/videos';
        case Protocol.OpenAIEmbedding:
            return '/v1/embeddings';
        case Protocol.OpenAIAudio:
            return '/v1/audio/speech';
        default:
            return '/v1/chat/completions';
    }
}

function escapeSingleQuotedShell(value: string): string {
    return value.replace(/'/g, `'\\''`);
}

export function buildLogCurl({
    origin,
    protocol,
    body,
    model,
}: {
    origin: string;
    protocol: number;
    body?: string;
    model?: string;
}): string {
    const base = (origin || 'https://your-domain.example').trim().replace(/\/+$/, '');
    const path = endpointPathForProtocol(protocol);
    const trimmedBody = body?.trim();
    const payload = trimmedBody || JSON.stringify({
        model: model || 'gpt-4o',
        messages: [{ role: 'user', content: 'Hello!' }],
    });

    const headers = protocol === Protocol.AnthropicMessage
        ? [
            `  -H 'x-api-key: <YOUR_API_KEY>'`,
            `  -H 'anthropic-version: 2023-06-01'`,
            `  -H 'Content-Type: application/json'`,
        ]
        : [
            `  -H 'Authorization: Bearer <YOUR_API_KEY>'`,
            `  -H 'Content-Type: application/json'`,
        ];

    return [
        `curl -sS '${base}${path}' \\`,
        ...headers.map((line) => `${line} \\`),
        `  -d '${escapeSingleQuotedShell(payload)}'`,
    ].join('\n');
}
