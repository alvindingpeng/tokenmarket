import fs from 'node:fs';
import path from 'node:path';
import type { Plugin } from 'vite';

const CORE_LOCALE_NAMESPACES = ['common', 'site', 'errorBoundary', 'landing', 'login', 'market', 'stepUp'];
const LOCALE_NAMES = ['zh_hans', 'zh_hant', 'en'] as const;

export function splitLocaleCatalog(raw: Record<string, unknown>) {
  const core: Record<string, unknown> = {};
  const app: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(raw)) {
    if (CORE_LOCALE_NAMESPACES.includes(k)) {
      core[k] = v;
    } else {
      app[k] = v;
    }
  }
  return { core, app };
}

/**
 * Emits tiered locale JSON assets (`locale-<lang>-core.<hash>.json` and `locale-<lang>-app.<hash>.json`)
 * while keeping `src/locales/*.json` intact as the single authoring source of truth.
 */
export function localeTierPlugin(): Plugin {
  const localesDir = path.resolve(import.meta.dirname, './src/locales');
  const VIRTUAL_ID = 'virtual:locale-tiers';
  const RESOLVED_ID = '\0' + VIRTUAL_ID;
  let isBuild = false;

  return {
    name: 'switchyard-locale-tiers',
    configResolved(config) {
      isBuild = config.command === 'build';
    },
    resolveId(id) {
      if (id === VIRTUAL_ID) return RESOLVED_ID;
    },
    load(id) {
      if (id !== RESOLVED_ID) return;
      if (isBuild) {
        const lines: string[] = [];
        for (const name of LOCALE_NAMES) {
          const full = JSON.parse(fs.readFileSync(path.join(localesDir, `${name}.json`), 'utf8')) as Record<string, unknown>;
          const { core, app } = splitLocaleCatalog(full);
          const coreRef = this.emitFile({
            type: 'asset',
            name: `locale-${name}-core.json`,
            source: JSON.stringify(core),
          });
          const appRef = this.emitFile({
            type: 'asset',
            name: `locale-${name}-app.json`,
            source: JSON.stringify(app),
          });
          lines.push(
            `  ${JSON.stringify(name)}: { core: import.meta.ROLLUP_FILE_URL_${coreRef}, app: import.meta.ROLLUP_FILE_URL_${appRef} },`,
          );
        }
        return `export const localeTierURLs = {\n${lines.join('\n')}\n};\n`;
      }
      const devEntries = LOCALE_NAMES.map(
        (name) => `  ${JSON.stringify(name)}: { core: '/__locales/${name}.core.json', app: '/__locales/${name}.app.json' },`,
      );
      return `export const localeTierURLs = {\n${devEntries.join('\n')}\n};\n`;
    },
    configureServer(server) {
      server.middlewares.use('/__locales/', (req, res, next) => {
        const match = /^\/?(zh_hans|zh_hant|en)\.(core|app)\.json/.exec(req.url || '');
        if (!match) return next();
        const [, name, tier] = match;
        const full = JSON.parse(fs.readFileSync(path.join(localesDir, `${name}.json`), 'utf8')) as Record<string, unknown>;
        const split = splitLocaleCatalog(full);
        res.setHeader('Content-Type', 'application/json; charset=utf-8');
        res.end(JSON.stringify(tier === 'core' ? split.core : split.app));
      });
    },
  };
}
