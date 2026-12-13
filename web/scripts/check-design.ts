/**
 * Design-language v2 static check (PostCSS AST + TSX + doc sync).
 * Enforces docs/design-language.md & AGENTS.md invariants across web/src and plugins/<id>/web:
 *
 * CSS (PostCSS):
 *   1. Colors outside :root: no hex (except #000000 on .sc-viewport), no rgb/rgba/hsl/hsla, no named colors.
 *   2. Typography: font-weight in {400, 600, 700}; no italic/oblique; font-family uses var(--sans/--mono);
 *      font-size uses var(--fs-*).
 *   3. Zero rounded corners: no border-radius except `0 !important` in global reset.
 *   4. Geometric motion: no opacity in @keyframes or transition; no `transition: all`;
 *      only `transform` transitions with `var(--dur-*)` durations (explicit exceptions via
 *      `/* design-lint-ignore-next-line *\/`).
 *   5. Burn-in guard safety: no `position: fixed` in plugins/<id>/web/*.css.
 *
 * TSX:
 *   6. No hardcoded hex colors in plugin TSX files; no literal hex/fontSize in inline `style={{...}}`.
 *
 * Docs:
 *   7. Every plugin directory under plugins/* must appear in AGENTS.md's plugin reference table.
 */
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';
import postcss, { type AtRule, type ChildNode, type Declaration, type Rule } from 'postcss';

const ROOT = path.resolve(import.meta.dir, '../..');
const violations: string[] = [];

const NAMED_COLORS = new Set([
  'aliceblue', 'antiquewhite', 'aqua', 'aquamarine', 'azure', 'beige', 'bisque', 'black',
  'blanchedalmond', 'blue', 'blueviolet', 'brown', 'burlywood', 'cadetblue', 'chartreuse',
  'chocolate', 'coral', 'cornflowerblue', 'cornsilk', 'crimson', 'cyan', 'darkblue', 'darkcyan',
  'darkgoldenrod', 'darkgray', 'darkgreen', 'darkgrey', 'darkkhaki', 'darkmagenta',
  'darkolivegreen', 'darkorange', 'darkorchid', 'darkred', 'darksalmon', 'darkseagreen',
  'darkslateblue', 'darkslategray', 'darkslategrey', 'darkturquoise', 'darkviolet', 'deeppink',
  'deepskyblue', 'dimgray', 'dimgrey', 'dodgerblue', 'firebrick', 'floralwhite', 'forestgreen',
  'fuchsia', 'gainsboro', 'ghostwhite', 'gold', 'goldenrod', 'gray', 'green', 'greenyellow',
  'grey', 'honeydew', 'hotpink', 'indianred', 'indigo', 'ivory', 'khaki', 'lavender',
  'lavenderblush', 'lawngreen', 'lemonchiffon', 'lightblue', 'lightcoral', 'lightcyan',
  'lightgoldenrodyellow', 'lightgray', 'lightgreen', 'lightgrey', 'lightpink', 'lightsalmon',
  'lightseagreen', 'lightskyblue', 'lightslategray', 'lightslategrey', 'lightsteelblue',
  'lightyellow', 'lime', 'limegreen', 'linen', 'magenta', 'maroon', 'mediumaquamarine',
  'mediumblue', 'mediumorchid', 'mediumpurple', 'mediumseagreen', 'mediumslateblue',
  'mediumspringgreen', 'mediumturquoise', 'mediumvioletred', 'midnightblue', 'mintcream',
  'mistyrose', 'moccasin', 'navajowhite', 'navy', 'oldlace', 'olive', 'olivedrab', 'orange',
  'orangered', 'orchid', 'palegoldenrod', 'palegreen', 'paleturquoise', 'palevioletred',
  'papayawhip', 'peachpuff', 'peru', 'pink', 'plum', 'powderblue', 'purple', 'rebeccapurple',
  'red', 'rosybrown', 'royalblue', 'saddlebrown', 'salmon', 'sandybrown', 'seagreen', 'seashell',
  'sienna', 'silver', 'skyblue', 'slateblue', 'slategray', 'slategrey', 'snow', 'springgreen',
  'steelblue', 'tan', 'teal', 'thistle', 'tomato', 'turquoise', 'violet', 'wheat', 'white',
  'whitesmoke', 'yellow', 'yellowgreen',
]);

const COLOR_PROPS = new Set([
  'color',
  'background',
  'background-color',
  'border',
  'border-top',
  'border-right',
  'border-bottom',
  'border-left',
  'border-color',
  'border-top-color',
  'border-right-color',
  'border-bottom-color',
  'border-left-color',
  'outline',
  'outline-color',
  'fill',
  'stroke',
  'box-shadow',
  'text-decoration-color',
  'caret-color',
]);

const ALLOWED_FONT_WEIGHTS = new Set(['400', '600', '700', 'inherit']);

function walk(dir: string, exts: string[]): string[] {
  const out: string[] = [];
  let entries: string[];
  try {
    entries = readdirSync(dir);
  } catch {
    return out;
  }
  for (const name of entries) {
    if (name === 'node_modules' || name === 'dist') continue;
    const full = path.join(dir, name);
    const st = statSync(full);
    if (st.isDirectory()) {
      out.push(...walk(full, exts));
    } else if (exts.some((ext) => name.endsWith(ext))) {
      out.push(full);
    }
  }
  return out;
}

function rel(file: string): string {
  return path.relative(ROOT, file).replace(/\\/g, '/');
}

function isIgnored(node: ChildNode): boolean {
  const prev = node.prev();
  if (!prev || prev.type !== 'comment') return false;
  return /design-lint-ignore-next-line\b/.test(prev.text);
}

function isRootRule(rule: Rule): boolean {
  return rule.selectors.every((s) => /^:root(?:\[[^\]]+\])?$/.test(s.trim()));
}

function isViewportRule(rule: Rule): boolean {
  return rule.selectors.every((s) => s.trim() === '.sc-viewport');
}

function isInsideKeyframes(node: ChildNode): boolean {
  let cur = node.parent;
  while (cur) {
    if (cur.type === 'atrule' && (cur as AtRule).name.endsWith('keyframes')) return true;
    cur = cur.parent;
  }
  return false;
}

function splitTopLevelCommas(value: string): string[] {
  const parts: string[] = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < value.length; i++) {
    const ch = value[i];
    if (ch === '(') depth++;
    else if (ch === ')') depth = Math.max(0, depth - 1);
    else if (ch === ',' && depth === 0) {
      parts.push(value.slice(start, i).trim());
      start = i + 1;
    }
  }
  const tail = value.slice(start).trim();
  if (tail) parts.push(tail);
  return parts;
}

function stripVarCalls(value: string): string {
  // Remove var(...) arguments so custom property names don't trigger named-color false positives.
  return value.replace(/var\([^)]*\)/g, '');
}

function checkCss(file: string, isPluginCss: boolean) {
  const raw = readFileSync(file, 'utf8');
  const root = postcss.parse(raw, { from: file });
  const fileRel = rel(file);

  root.walkDecls((decl: Declaration) => {
    if (isIgnored(decl)) return;

    const line = decl.source?.start?.line ?? 1;
    const prop = decl.prop.toLowerCase();
    const val = decl.value.trim();
    const parentRule = decl.parent?.type === 'rule' ? (decl.parent as Rule) : null;
    const inRoot = parentRule ? isRootRule(parentRule) : false;
    const inViewport = parentRule ? isViewportRule(parentRule) : false;
    const inKeyframes = isInsideKeyframes(decl);

    // 1. Colors outside :root
    if (!inRoot && !prop.startsWith('--')) {
      const hexMatches = val.match(/#[0-9a-fA-F]{3,8}\b/g);
      if (hexMatches) {
        for (const hex of hexMatches) {
          if (inViewport && hex.toLowerCase() === '#000000') continue;
          violations.push(`${fileRel}:${line} hardcoded hex color ${hex} outside :root`);
        }
      }

      const fnMatches = val.match(/\b(?:rgba?|hsla?)\s*\(/gi);
      if (fnMatches) {
        violations.push(`${fileRel}:${line} hardcoded color function in "${prop}: ${val}" (use a :root token)`);
      }

      if (COLOR_PROPS.has(prop)) {
        const cleaned = stripVarCalls(val).toLowerCase();
        const words = cleaned.match(/\b[a-z]+\b/g) ?? [];
        for (const w of words) {
          if (NAMED_COLORS.has(w)) {
            violations.push(`${fileRel}:${line} hardcoded named color "${w}" in "${prop}" (use a :root token)`);
          }
        }
      }
    }

    // 2. Typography
    if (prop === 'font-weight' && !inRoot) {
      if (!ALLOWED_FONT_WEIGHTS.has(val) && !/^var\(--/.test(val)) {
        violations.push(`${fileRel}:${line} font-weight "${val}" not allowed (use 400, 600, or 700)`);
      }
    }

    if (prop === 'font-style' && /\b(?:italic|oblique)\b/i.test(val)) {
      violations.push(`${fileRel}:${line} font-style "${val}" forbidden (no italic)`);
    }

    if (prop === 'font-family' && !inRoot) {
      if (val !== 'inherit' && !/^var\(--(?:sans|mono)\)$/.test(val)) {
        violations.push(`${fileRel}:${line} font-family "${val}" must use var(--sans) or var(--mono)`);
      }
    }

    if (prop === 'font-size' && !inRoot) {
      if (val !== 'inherit' && !/^var\(--fs-[a-z0-9-]+\)$/.test(val)) {
        violations.push(`${fileRel}:${line} font-size "${val}" must use a var(--fs-*) token`);
      }
    }

    // 3. Zero rounded corners
    if (prop === 'border-radius') {
      if (!(val === '0' && decl.important)) {
        violations.push(`${fileRel}:${line} non-zero border-radius forbidden`);
      }
    }

    // 4. Geometric motion
    if (inKeyframes && prop === 'opacity') {
      violations.push(`${fileRel}:${line} opacity in @keyframes forbidden (use geometric motion)`);
    }

    if (prop === 'transition' && val !== 'none') {
      for (const segment of splitTopLevelCommas(val)) {
        const tokens = segment.split(/\s+/);
        const targetProp = tokens[0]?.toLowerCase() ?? '';
        if (targetProp === 'all') {
          violations.push(`${fileRel}:${line} "transition: all" forbidden`);
        } else if (targetProp === 'opacity') {
          violations.push(`${fileRel}:${line} opacity transition forbidden (use geometric motion)`);
        } else if (targetProp && targetProp !== 'transform') {
          violations.push(
            `${fileRel}:${line} non-transform transition "${targetProp}" forbidden (use transform or add design-lint-ignore-next-line)`
          );
        }

        if (/\b\d+(?:\.\d+)?m?s\b/i.test(segment)) {
          violations.push(
            `${fileRel}:${line} literal transition duration in "${segment}" (use var(--dur-*) token)`
          );
        }
      }
    }

    // 5. No position: fixed inside plugin CSS (renders inside transformed .sc-deck)
    if (isPluginCss && prop === 'position' && val.toLowerCase() === 'fixed') {
      violations.push(`${fileRel}:${line} "position: fixed" forbidden in plugin CSS (.sc-deck is transformed)`);
    }
  });
}

function checkTsx(file: string, isPluginTsx: boolean) {
  const raw = readFileSync(file, 'utf8');
  const lines = raw.split('\n');
  const fileRel = rel(file);

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const prev = i > 0 ? lines[i - 1] : '';
    if (/design-lint-ignore-next-line\b/.test(prev)) continue;

    if (isPluginTsx) {
      const hexMatches = line.match(/['"`]#[0-9a-fA-F]{3,8}['"`]/g);
      if (hexMatches) {
        for (const hex of hexMatches) {
          violations.push(`${fileRel}:${i + 1} hardcoded hex color ${hex} in plugin TSX (use CSS variable)`);
        }
      }
    }

    // Inline style={{ ... }} checks across all TSX files
    if (/style=\{\{/.test(line)) {
      const hexInStyle = line.match(/#[0-9a-fA-F]{3,8}\b/g);
      if (hexInStyle) {
        violations.push(`${fileRel}:${i + 1} hardcoded hex color in inline style (${hexInStyle.join(', ')})`);
      }
      const fsInStyle = line.match(/\bfontSize\s*:\s*(?:\d+|['"`][^'"`]*['"`])/);
      if (fsInStyle && !/var\(--fs-/.test(fsInStyle[0])) {
        violations.push(`${fileRel}:${i + 1} hardcoded fontSize in inline style (use CSS class / var(--fs-*))`);
      }
    }
  }
}

function checkDocsSync() {
  const agentsPath = path.join(ROOT, 'AGENTS.md');
  if (!existsSync(agentsPath)) return;
  const agentsContent = readFileSync(agentsPath, 'utf8');
  const pluginsDir = path.join(ROOT, 'plugins');
  const pluginIds = readdirSync(pluginsDir).filter((name) => {
    const full = path.join(pluginsDir, name);
    return statSync(full).isDirectory() && existsSync(path.join(full, 'plugin.toml'));
  });

  for (const id of pluginIds) {
    const pattern = new RegExp(`\\|\\s*\`${id.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\`\\s*\\|`);
    if (!pattern.test(agentsContent)) {
      violations.push(`AGENTS.md missing plugin "${id}" in Existing Plugins Reference table`);
    }
  }
}

const webCssFiles = walk(path.join(ROOT, 'web/src'), ['.css']);
const pluginCssFiles = walk(path.join(ROOT, 'plugins'), ['.css']);
for (const f of webCssFiles) checkCss(f, false);
for (const f of pluginCssFiles) checkCss(f, true);

const webTsxFiles = walk(path.join(ROOT, 'web/src'), ['.tsx']);
const pluginTsxFiles = walk(path.join(ROOT, 'plugins'), ['.tsx']);
for (const f of webTsxFiles) checkTsx(f, false);
for (const f of pluginTsxFiles) checkTsx(f, true);

checkDocsSync();

if (violations.length > 0) {
  console.error(`Design check failed (${violations.length} violation${violations.length > 1 ? 's' : ''}):`);
  for (const v of violations) console.error(`  - ${v}`);
  process.exit(1);
}

console.log(
  `Design check passed (${webCssFiles.length + pluginCssFiles.length} CSS, ${webTsxFiles.length + pluginTsxFiles.length} TSX, AGENTS.md plugin sync).`
);
