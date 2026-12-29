import { apiRequest } from './client';

export interface PlaygroundToolCall {
    id: string;
    type: 'function';
    function: {
        name: string;
        arguments: string;
    };
}

export interface PlaygroundMessage {
    role: 'system' | 'user' | 'assistant' | 'tool';
    content: string;
    tool_calls?: PlaygroundToolCall[];
    tool_call_id?: string;
}

export interface PlaygroundToolSchema {
    type: 'function';
    function: {
        name: string;
        description?: string;
        parameters?: Record<string, unknown>;
    };
}

export interface PlaygroundStreamMetrics {
    firstTokenMs?: number;
    durationMs: number;
    promptTokens?: number;
    completionTokens?: number;
    tokensPerSec?: number;
    estimatedCost?: number;
    inputPricePerM?: number;
    outputPricePerM?: number;
    channel?: string;
    resolvedModel?: string;
    promptTag?: string;
    toolCalls?: PlaygroundToolCall[];
}

export interface PlaygroundChatParams {
    apiKeyId: number;
    model: string;
    messages: PlaygroundMessage[];
    tools?: PlaygroundToolSchema[];
    promptId?: string;
    promptVariables?: Record<string, string>;
    temperature?: number;
    maxTokens?: number;
}

export interface PlaygroundStreamCallbacks {
    onDelta: (text: string, reasoning?: string) => void;
    onComplete: (metrics: PlaygroundStreamMetrics) => void;
    onError: (err: Error) => void;
}

export interface PlaygroundMCPCallResult {
    server: string;
    tool_name: string;
    duration_ms: number;
    cost: string;
    result: unknown;
}

export function callPlaygroundMCPTool(params: {
    apiKeyId: number;
    serverSlug: string;
    toolName: string;
    arguments: Record<string, unknown>;
}): Promise<PlaygroundMCPCallResult> {
    return apiRequest<PlaygroundMCPCallResult>('/api/v1/playground/mcp-call', {
        method: 'POST',
        body: {
            api_key_id: params.apiKeyId,
            server_slug: params.serverSlug,
            tool_name: params.toolName,
            arguments: params.arguments,
        },
    });
}

function parseHeaderFloat(headers: Headers, name: string): number | undefined {
    const raw = headers.get(name);
    if (!raw) return undefined;
    const n = Number(raw);
    return Number.isFinite(n) ? n : undefined;
}

export async function streamPlaygroundChat(
    params: PlaygroundChatParams,
    callbacks: PlaygroundStreamCallbacks,
    signal?: AbortSignal,
): Promise<void> {
    const startedAt = performance.now();
    let firstTokenMs: number | undefined;
    let promptTokens: number | undefined;
    let completionTokens: number | undefined;
    let chunkCompletionCount = 0;
    const toolCallMap = new Map<number, PlaygroundToolCall>();

    try {
        const res = await fetch('./api/v1/playground/chat', {
            method: 'POST',
            credentials: 'include',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                api_key_id: params.apiKeyId,
                model: params.model,
                messages: params.messages,
                ...(params.tools && params.tools.length > 0 ? { tools: params.tools } : {}),
                ...(params.promptId ? { prompt_id: params.promptId } : {}),
                ...(params.promptVariables && Object.keys(params.promptVariables).length > 0
                    ? { prompt_variables: params.promptVariables }
                    : {}),
                ...(params.temperature !== undefined ? { temperature: params.temperature } : {}),
                ...(params.maxTokens !== undefined && params.maxTokens > 0 ? { max_tokens: params.maxTokens } : {}),
            }),
            signal,
        });

        if (!res.ok) {
            const text = await res.text().catch(() => '');
            let msg = `HTTP ${res.status}`;
            try {
                const parsed = JSON.parse(text) as { error?: { message?: string }; message?: string };
                msg = parsed.error?.message || parsed.message || msg;
            } catch {
                if (text.trim()) msg = text.trim().slice(0, 200);
            }
            throw new Error(msg);
        }

        if (!res.body) {
            throw new Error('Empty response stream');
        }

        const headerCost = parseHeaderFloat(res.headers, 'X-Switchyard-Cost');
        const inputPricePerM = parseHeaderFloat(res.headers, 'X-Switchyard-Price-Input');
        const outputPricePerM = parseHeaderFloat(res.headers, 'X-Switchyard-Price-Output');
        const channel = res.headers.get('X-Switchyard-Channel') || undefined;
        const resolvedModel = res.headers.get('X-Switchyard-Model') || undefined;
        const promptTag = res.headers.get('X-Switchyard-Prompt') || undefined;

        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let buffer = '';

        const processLine = (rawLine: string) => {
            const line = rawLine.trim();
            if (!line || line.startsWith(':') || !line.startsWith('data:')) return;
            const dataStr = line.slice(5).trim();
            if (!dataStr || dataStr === '[DONE]') return;

            let parsed: {
                error?: { message?: string };
                choices?: Array<{
                    delta?: {
                        content?: string;
                        reasoning_content?: string;
                        tool_calls?: Array<{
                            index?: number;
                            id?: string;
                            type?: string;
                            function?: { name?: string; arguments?: string };
                        }>;
                    };
                    message?: {
                        content?: string;
                        reasoning_content?: string;
                        tool_calls?: PlaygroundToolCall[];
                    };
                }>;
                usage?: { prompt_tokens?: number; completion_tokens?: number };
            };
            try {
                parsed = JSON.parse(dataStr);
            } catch {
                return;
            }
            if (parsed.error?.message) {
                throw new Error(parsed.error.message);
            }
            if (parsed.usage) {
                if (typeof parsed.usage.prompt_tokens === 'number') promptTokens = parsed.usage.prompt_tokens;
                if (typeof parsed.usage.completion_tokens === 'number') completionTokens = parsed.usage.completion_tokens;
            }
            const choice = parsed.choices?.[0];
            const deltaText = choice?.delta?.content ?? choice?.message?.content ?? '';
            const deltaReasoning = choice?.delta?.reasoning_content ?? choice?.message?.reasoning_content ?? '';
            if (deltaText || deltaReasoning) {
                if (firstTokenMs === undefined) {
                    firstTokenMs = Math.round(performance.now() - startedAt);
                }
                if (deltaText) chunkCompletionCount += 1;
                callbacks.onDelta(deltaText, deltaReasoning || undefined);
            }
            const deltaCalls = choice?.delta?.tool_calls;
            if (Array.isArray(deltaCalls)) {
                for (const tc of deltaCalls) {
                    const idx = tc.index ?? 0;
                    const existing = toolCallMap.get(idx) ?? {
                        id: tc.id || `call_${idx}`,
                        type: 'function' as const,
                        function: { name: '', arguments: '' },
                    };
                    if (tc.id) existing.id = tc.id;
                    if (tc.function?.name) existing.function.name += tc.function.name;
                    if (tc.function?.arguments) existing.function.arguments += tc.function.arguments;
                    toolCallMap.set(idx, existing);
                }
            }
            if (Array.isArray(choice?.message?.tool_calls)) {
                choice.message.tool_calls.forEach((tc, idx) => {
                    toolCallMap.set(idx, tc);
                });
            }
        };

        while (true) {
            const { value, done } = await reader.read();
            if (done) break;
            buffer += decoder.decode(value, { stream: true });
            let nlIdx = buffer.indexOf('\n');
            while (nlIdx !== -1) {
                const line = buffer.slice(0, nlIdx);
                buffer = buffer.slice(nlIdx + 1);
                processLine(line);
                nlIdx = buffer.indexOf('\n');
            }
        }
        buffer += decoder.decode();
        if (buffer.trim()) {
            for (const tailLine of buffer.split('\n')) {
                processLine(tailLine);
            }
        }

        const durationMs = Math.max(1, Math.round(performance.now() - startedAt));
        const genSeconds = Math.max(0.05, (durationMs - (firstTokenMs ?? 0)) / 1000);
        const outTokens = completionTokens ?? chunkCompletionCount;
        let estimatedCost = headerCost;
        if (
            estimatedCost === undefined &&
            inputPricePerM !== undefined &&
            outputPricePerM !== undefined &&
            (promptTokens !== undefined || completionTokens !== undefined)
        ) {
            estimatedCost =
                ((promptTokens ?? 0) * inputPricePerM + (completionTokens ?? 0) * outputPricePerM) / 1_000_000;
        }
        const toolCalls = toolCallMap.size > 0 ? Array.from(toolCallMap.values()) : undefined;
        callbacks.onComplete({
            firstTokenMs,
            durationMs,
            promptTokens,
            completionTokens,
            tokensPerSec: outTokens > 0 ? Number((outTokens / genSeconds).toFixed(1)) : undefined,
            estimatedCost,
            inputPricePerM,
            outputPricePerM,
            channel,
            resolvedModel,
            promptTag,
            toolCalls,
        });
    } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') {
            const durationMs = Math.max(1, Math.round(performance.now() - startedAt));
            callbacks.onComplete({
                firstTokenMs,
                durationMs,
                promptTokens,
                completionTokens,
            });
            return;
        }
        callbacks.onError(err instanceof Error ? err : new Error(String(err)));
    }
}
