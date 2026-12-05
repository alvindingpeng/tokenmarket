import { LayoutTemplate } from 'lucide-react';
import { useTranslations } from 'use-intl';
import { useTheme } from '@/provider/theme';
import { cn } from '@/lib/utils';

interface TemplateSwitchProps {
    variant?: 'header' | 'sidebar';
    collapsed?: boolean;
    className?: string;
}

// TemplateSwitch 模版一键切换按钮: 在「雅白画廊 (atelier)」与用户上次使用的经典模版之间切换。
export function TemplateSwitch({ variant = 'header', collapsed = false, className }: TemplateSwitchProps) {
    const t = useTranslations('atelier');
    const { theme, toggleAtelier } = useTheme();
    const isAtelier = theme === 'atelier';
    const label = isAtelier ? t('switchToClassic') : t('switchToAtelier');

    if (variant === 'sidebar') {
        return (
            <button
                type="button"
                onClick={toggleAtelier}
                title={label}
                aria-label={label}
                className={cn(
                    'flex w-full items-center gap-2.5 rounded-xl border border-sidebar-border bg-card px-3 py-2 text-xs font-medium text-foreground shadow-2xs transition-colors hover:bg-sidebar-accent',
                    collapsed && 'justify-center px-0',
                    className,
                )}
            >
                <LayoutTemplate className="size-4 shrink-0 text-accent" />
                {!collapsed && <span className="truncate">{label}</span>}
            </button>
        );
    }

    return (
        <button
            type="button"
            onClick={toggleAtelier}
            title={label}
            aria-label={label}
            aria-pressed={isAtelier}
            className={cn(
                'inline-flex min-h-7 shrink-0 items-center gap-1.5 rounded-full border border-border bg-background px-2.5 py-1 text-xs font-medium text-foreground transition-colors hover:bg-secondary',
                className,
            )}
        >
            <LayoutTemplate className="size-3.5 shrink-0 text-accent" />
            <span className="hidden sm:inline">{label}</span>
        </button>
    );
}
