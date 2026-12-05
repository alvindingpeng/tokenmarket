import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';

type Theme = 'light' | 'dark' | 'system' | 'white' | 'compact' | 'atelier';
type ResolvedTheme = 'light' | 'dark';

const LAST_CLASSIC_KEY = 'theme-last-classic';
const VALID_THEMES = new Set<Theme>(['light', 'dark', 'system', 'white', 'compact', 'atelier']);

function isThemeValue(value: string | null): value is Theme {
    return value !== null && VALID_THEMES.has(value as Theme);
}

interface ThemeContextValue {
    theme: Theme;
    resolvedTheme: ResolvedTheme;
    setTheme: (theme: string) => void;
    toggleAtelier: () => void;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

export function ThemeProvider({ children }: { children: ReactNode }) {
    const [theme, setThemeState] = useState<Theme>(() => {
        const storedTheme = localStorage.getItem('theme');
        return isThemeValue(storedTheme) ? storedTheme : 'system';
    });
    const [systemTheme, setSystemTheme] = useState<ResolvedTheme>(() =>
        window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
    );
    const resolvedTheme: ResolvedTheme = theme === 'system' ? systemTheme : theme === 'dark' ? 'dark' : 'light';

    useEffect(() => {
        const mediaQuery = window.matchMedia('(prefers-color-scheme: dark)');

        const handleChange = (event: MediaQueryListEvent) => {
            setSystemTheme(event.matches ? 'dark' : 'light');
        };

        mediaQuery.addEventListener('change', handleChange);
        return () => mediaQuery.removeEventListener('change', handleChange);
    }, []);

    useEffect(() => {
        const root = document.documentElement;
        const isAtelier = theme === 'atelier';
        const isWhite = theme === 'white' || theme === 'compact';
        root.classList.toggle('dark', resolvedTheme === 'dark');
        root.classList.toggle('theme-white', isWhite);
        root.classList.toggle('theme-compact', theme === 'compact');
        root.classList.toggle('theme-atelier', isAtelier);
        root.style.colorScheme = resolvedTheme;
        document.querySelector('meta[name="theme-color"]')?.setAttribute(
            'content',
            isAtelier ? '#f8f7f4' : isWhite ? '#f7f8fa' : resolvedTheme === 'dark' ? '#413a2c' : '#eae9e3'
        );
        localStorage.setItem('theme', theme);
        if (!isAtelier) {
            localStorage.setItem(LAST_CLASSIC_KEY, theme);
        }
    }, [resolvedTheme, theme]);

    const setTheme = (value: string) => {
        if (isThemeValue(value)) {
            setThemeState(value);
        }
    };

    const toggleAtelier = () => {
        if (theme === 'atelier') {
            const last = localStorage.getItem(LAST_CLASSIC_KEY);
            setThemeState(isThemeValue(last) && last !== 'atelier' ? last : 'white');
            return;
        }
        localStorage.setItem(LAST_CLASSIC_KEY, theme);
        setThemeState('atelier');
    };

    return (
        <ThemeContext value={{ theme, resolvedTheme, setTheme, toggleAtelier }}>
            {children}
        </ThemeContext>
    );
}

export function useTheme() {
    const context = useContext(ThemeContext);
    if (!context) {
        throw new Error('useTheme must be used within ThemeProvider');
    }
    return context;
}
