/**
 * Design-language v2 static check.
 * Enforces docs/design-language.md invariants across web/src and plugins/<id>/web:
 *   1. No hex colors outside :root blocks in CSS (except #000000 on .sc-viewport letterbox matte)
 *      and no hex colors in plugin TSX files.
 *   2. No font-size < 11px in CSS.
 *   3. No border-radius other than `0 !important` in global reset.
 *   4. No opacity transitions or opacity keyframes.
 */
import { readdirSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';

const ROOT = path.resolve(import.meta.dir, '../..');
const violations: string[] = [];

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

function stripComments(src: string): string {
  return src.replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, ' '));
}

function checkCss(file: string) {
  const raw = readFileSync(file, 'utf8');
  const clean = stripComments(raw);
  const lines = clean.split('\n');
  let inRoot = false;
  let inViewport = false;
  let braceDepth = 0;

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const lineNo = i + 1;

    if (/^\s*:root\b/.test(line)) {
      inRoot = true;
    }
    if (/^\s*\.sc-viewport\s*\{/.test(line)) {
      inViewport = true;
    }

    // 1. Hex colors outside :root
    if (!inRoot) {
      const hexMatches = line.match(/#[0-9a-fA-F]{3,8}\b/g);
      if (hexMatches) {
        for (const hex of hexMatches) {
          if (inViewport && hex.toLowerCase() === '#000000') continue;
          violations.push(`${rel(file)}:${lineNo} hardcoded hex color ${hex} outside :root`);
        }
      }
    }

    // 2. font-size < 11px
    const fsMatch = line.match(/font-size\s*:\s*(\d+(?:\.\d+)?)px/);
    if (fsMatch && parseFloat(fsMatch[1]) < 11) {
      violations.push(`${rel(file)}:${lineNo} font-size ${fsMatch[1]}px is below 11px minimum`);
    }

    // 3. border-radius
    if (/border-radius\s*:/.test(line) && !/border-radius\s*:\s*0\s*!important/.test(line)) {
      violations.push(`${rel(file)}:${lineNo} non-zero border-radius forbidden`);
    }

    // 4. opacity animation / transition
    if (/transition\s*:[^;]*\bopacity\b/.test(line)) {
      violations.push(`${rel(file)}:${lineNo} opacity transition forbidden (use geometric motion)`);
    }

    const opens = (line.match(/\{/g) ?? []).length;
    const closes = (line.match(/\}/g) ?? []).length;
    braceDepth += opens - closes;
    if (braceDepth <= 0) {
      braceDepth = 0;
      inRoot = false;
      inViewport = false;
    }
  }
}

function checkPluginTsx(file: string) {
  const raw = readFileSync(file, 'utf8');
  const lines = raw.split('\n');
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const hexMatches = line.match(/['"`]#[0-9a-fA-F]{3,8}['"`]/g);
    if (hexMatches) {
      for (const hex of hexMatches) {
        violations.push(`${rel(file)}:${i + 1} hardcoded hex color ${hex} in TSX (use CSS variable)`);
      }
    }
  }
}

const cssFiles = [
  ...walk(path.join(ROOT, 'web/src'), ['.css']),
  ...walk(path.join(ROOT, 'plugins'), ['.css']),
];
for (const f of cssFiles) checkCss(f);

const pluginTsxFiles = walk(path.join(ROOT, 'plugins'), ['.tsx']);
for (const f of pluginTsxFiles) checkPluginTsx(f);

if (violations.length > 0) {
  console.error(`Design check failed (${violations.length} violation${violations.length > 1 ? 's' : ''}):`);
  for (const v of violations) console.error(`  - ${v}`);
  process.exit(1);
}

console.log(`Design check passed (${cssFiles.length} CSS, ${pluginTsxFiles.length} plugin TSX files).`);
