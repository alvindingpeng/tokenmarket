export type QuickstartTarget =
    | 'claude_code'
    | 'codex'
    | 'cursor'
    | 'openai_python'
    | 'anthropic_sdk'
    | 'curl';

export const QUICKSTART_TARGETS: readonly QuickstartTarget[] = [
    'claude_code',
    'codex',
    'cursor',
    'openai_python',
    'anthropic_sdk',
    'curl',
] as const;

export interface QuickstartInput {
    target: QuickstartTarget;
    origin: string;
    apiKey?: string;
    model?: string;
}

export interface QuickstartSnippet {
    language: string;
    filename?: string;
    code: string;
}

const DEFAULT_ANTHROPIC_MODEL = 'claude-sonnet-4-5';
const DEFAULT_OPENAI_MODEL = 'gpt-4o';

export function buildQuickstartSnippet({ target, origin, apiKey, model }: QuickstartInput): QuickstartSnippet {
    const base = (origin || 'https://your-domain.example').trim().replace(/\/+$/, '');
    const key = apiKey?.trim() || '<YOUR_API_KEY>';
    const isAnthropicTarget = target === 'claude_code' || target === 'anthropic_sdk';
    const pickedModel = model?.trim() || (isAnthropicTarget ? DEFAULT_ANTHROPIC_MODEL : DEFAULT_OPENAI_MODEL);

    switch (target) {
        case 'claude_code':
            return {
                language: 'bash',
                code: [
                    `export ANTHROPIC_BASE_URL="${base}"`,
                    `export ANTHROPIC_AUTH_TOKEN="${key}"`,
                    `export ANTHROPIC_MODEL="${pickedModel}"`,
                    `claude`,
                ].join('\n'),
            };
        case 'codex':
            return {
                language: 'bash',
                code: [
                    `export OPENAI_BASE_URL="${base}/v1"`,
                    `export OPENAI_API_KEY="${key}"`,
                    `codex --model "${pickedModel}"`,
                ].join('\n'),
            };
        case 'cursor':
            return {
                language: 'text',
                code: [
                    `OpenAI Base URL : ${base}/v1`,
                    `API Key         : ${key}`,
                    `Model Name      : ${pickedModel}`,
                ].join('\n'),
            };
        case 'openai_python':
            return {
                language: 'python',
                filename: 'quickstart.py',
                code: [
                    `from openai import OpenAI`,
                    ``,
                    `client = OpenAI(`,
                    `    base_url="${base}/v1",`,
                    `    api_key="${key}",`,
                    `)`,
                    ``,
                    `resp = client.chat.completions.create(`,
                    `    model="${pickedModel}",`,
                    `    messages=[{"role": "user", "content": "Hello!"}],`,
                    `)`,
                    `print(resp.choices[0].message.content)`,
                ].join('\n'),
            };
        case 'anthropic_sdk':
            return {
                language: 'python',
                filename: 'claude_quickstart.py',
                code: [
                    `import anthropic`,
                    ``,
                    `client = anthropic.Anthropic(`,
                    `    base_url="${base}",`,
                    `    api_key="${key}",`,
                    `)`,
                    ``,
                    `msg = client.messages.create(`,
                    `    model="${pickedModel}",`,
                    `    max_tokens=1024,`,
                    `    messages=[{"role": "user", "content": "Hello!"}],`,
                    `)`,
                    `print(msg.content[0].text)`,
                ].join('\n'),
            };
        case 'curl':
        default:
            return {
                language: 'bash',
                code: [
                    `curl -sS ${base}/v1/chat/completions \\`,
                    `  -H "Authorization: Bearer ${key}" \\`,
                    `  -H "Content-Type: application/json" \\`,
                    `  -d '{"model":"${pickedModel}","messages":[{"role":"user","content":"Hello!"}]}'`,
                ].join('\n'),
            };
    }
}
