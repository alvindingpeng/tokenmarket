export interface PlaygroundMessage {
    role: 'system' | 'user' | 'assistant';
    content: string;
}

export interface PlaygroundStreamMetrics {
    firstTokenMs?: number;
    durationMs: number;
    promptTokens?: number;
    completionTokens?: number;
    tokensPerSec?: number;
}

export interface PlaygroundChatParams {
    apiKeyId: number;
    model: string;
    messages: PlaygroundMessage[];
    temperature?: number;
    maxTokens?: number;
}

export interface PlaygroundStreamCallbacks {
    onDelta: (text: string, reasoning?: string) => void;
    onComplete: (metrics: PlaygroundStreamMetrics) => void;
    onError: (err: Error) => void;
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

    try {
        const res = await fetch('./api/v1/playground/chat', {
            method: 'POST',
            credentials: 'include',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                api_key_id: params.apiKeyId,
                model: params.model,
                messages: params.messages,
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
                    delta?: { content?: string; reasoning_content?: string };
                    message?: { content?: string; reasoning_content?: string };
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
        callbacks.onComplete({
            firstTokenMs,
            durationMs,
            promptTokens,
            completionTokens,
            tokensPerSec: outTokens > 0 ? Number((outTokens / genSeconds).toFixed(1)) : undefined,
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
