type Kind = 'plain' | 'keyword' | 'string' | 'number' | 'comment' | 'name' | 'added' | 'removed';
export interface Token { kind: Kind; value: string }

const languages = new Map<string, { label: string; keywords: Set<string> }>();
function define(label: string, aliases: string, words = '') {
  const language = { label, keywords: new Set(words.split(' ')) };
  for (const alias of [label.toLowerCase(), ...aliases.split(' ')]) {
    if (alias) languages.set(alias, language);
  }
}

define('Python', 'py', 'and as assert async await break class continue def del elif else except False finally for from global if import in is lambda match case None nonlocal not or pass raise return True try while with yield');

const common = 'break case catch class const continue default do else enum false for if import new null return static switch this throw true try void while';
const js = common + ' as async await debugger delete export extends finally from function get in instanceof let of set super typeof undefined var yield';
const c = 'auto break case char const continue default do double else enum extern float for goto if int long register return short signed sizeof static struct switch typedef union unsigned void volatile while';
const jvm = common + ' abstract boolean byte char double extends final finally float implements instanceof int interface long native package private protected public short super synchronized throws transient var';
define('JavaScript', 'js jsx', js);
define('TypeScript', 'ts tsx', js + ' abstract any boolean declare implements interface is keyof namespace never number private protected public readonly satisfies string type unknown');
define('Rust', 'rs', 'as async await break const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while');
define('Go', 'golang', 'break case chan const continue default defer else fallthrough false for func go goto if import interface map nil package range return select struct switch true type var');
define('C', 'h', c);
define('C++', 'cpp hpp', c + ' bool catch class constexpr delete explicit false friend inline namespace new noexcept nullptr operator override private protected public template this throw true try typename using virtual');
define('Swift', '', common + ' as async await deinit extension fileprivate func guard in init inout internal is let nil open private protocol public repeat self struct throws typealias var where');
define('Java', '', jvm);
define('Kotlin', 'kt', jvm + ' as by companion data fun in internal is object open override suspend typealias val when');
define('Bash', 'sh zsh shell', 'alias break case cd continue declare do done echo elif else esac eval exit export false fi for function if in local printf read return set shift source then true unset until while');
define('SQL', '', 'add all alter and as asc avg begin between by case commit count create database default delete desc distinct drop else end exists false from full group having in index inner insert into is join left like limit max min not null offset on or order outer primary references returning right select set sum table then true union unique update values view when where with');

define('JSON', '', 'true false null');
define('JSONC', '', 'true false null');
define('TOML', '', 'true false');
define('YAML', 'yml', 'true false null yes no');

define('HTML', '');
define('XML', '');
define('Svelte', '');
define('CSS', '');
define('SCSS', '');
define('Diff', 'patch');
define('Markdown', 'md');

export function languageLabel(language: string) {
  const id = language.toLowerCase();
  return languages.get(id)?.label ?? (/^[\w.+#-]{1,48}$/.test(id) ? id : '');
}

const mdToken = /^(?:#{1,6}|>|[-*]|\d+\.)[ \t]+|`+[^`\n]*`+|\*\*[^*\n]+\*\*|\[[^\[\]\n]+\]/gmy;
const openTag = /<\/?[a-z!][\w:.-]*/iy;
const selector = /[.@#$][\w-]+/y;
const shellVar = /\$(?:\{[^{}\n]*\}|[\w@#?*!\-]+)/y;
const directive = /#[ \t]*[a-z]+/iy;
const section = /\[\[?[a-zA-Z0-9_."'-]+\]\]?/y;
const key = /[a-zA-Z_][\w.-]*/y;
const assignment = /[ \t]*[:=]/y;
const identifier = /[a-zA-Z_]\w*/y;
const number = /0[xob][\da-f_]+|(?:\d[\d_]*(?:\.[\d_]*)?|\.\d+)(?:e[+-]?\d+)?/iy;

function quotedEnd(code: string, start: number, delimiter: string) {
  let i = start + delimiter.length;
  while (i < code.length) {
    if (code.startsWith(delimiter, i)) return i + delimiter.length;
    if (code[i] === '\n' && delimiter.length === 1 && delimiter !== '`') break;
    i += code[i] === '\\' ? 2 : 1;
  }
  return Math.min(i, code.length);
}

export function highlight(code: string, language: string): Token[] {
  const syntax = languages.get(language.toLowerCase());
  const plain: Token = { kind: 'plain', value: code };
  if (!syntax || code.length > 128_000) return [plain];
  const { label, keywords } = syntax;
  const config = ['YAML', 'TOML', 'JSON', 'JSONC'].includes(label);
  const hash = ['Python', 'Bash', 'YAML', 'TOML'].includes(label);
  const css = label === 'CSS' || label === 'SCSS';
  const markup = ['HTML', 'XML', 'Svelte'].includes(label);
  const jsx = /^(jsx|tsx)$/i.test(language);
  const ident = config || css || markup ? key : identifier;
  let inTag = false;
  const sql = label === 'SQL';
  const cFamily = label === 'C' || label === 'C++';
  const backtick = ['JavaScript', 'TypeScript', 'Bash', 'Go', 'SQL'].includes(label);
  const tokens: Token[] = [];
  let i = 0, start = 0;
  function emit(kind: Kind, end: number) {
    if (i > start) tokens.push({ kind: 'plain', value: code.slice(start, i) });
    tokens.push({ kind, value: code.slice(i, end) });
    i = start = end;
  }

  function isKey(end: number) {
    assignment.lastIndex = end;
    return (config || css || inTag) && assignment.test(code);
  }

  // Bound DOM work for large pastes. Unstyled tails are still searchable and copyable.
  while (i < code.length && tokens.length < 4096) {
    const ch = code[i];
    shellVar.lastIndex = directive.lastIndex = section.lastIndex = openTag.lastIndex = selector.lastIndex = i;
    if (label === 'Diff') {
      const newline = code.indexOf('\n', i);
      const end = newline < 0 ? code.length : newline + 1;
      if (code.startsWith('@@', i) || code.startsWith('diff ', i)) emit('keyword', end);
      else if (ch === '+' || ch === '-') emit(ch === '+' ? 'added' : 'removed', end);
      else i = end;
    } else if (label === 'Markdown') {
      mdToken.lastIndex = i;
      const marker = mdToken.exec(code)?.[0];
      if (!marker) i++;
      else emit(marker.startsWith('`') ? 'string' : marker.endsWith('*') || marker.endsWith(']') ? 'name' : 'keyword', mdToken.lastIndex);
    } else if (markup && code.startsWith('<!--', i)) {
      const end = code.indexOf('-->', i + 4);
      emit('comment', end < 0 ? code.length : end + 3);
    } else if ((markup || jsx) && openTag.test(code)) {
      inTag = true;
      emit('keyword', openTag.lastIndex);
    } else if (inTag && ch === '>') {
      inTag = false;
      emit('keyword', i + 1);
    } else if (markup && !inTag) {
      i++;
    } else if (css && selector.test(code)) {
      emit(ch === '#' && /^#[\da-f]{3,8}$/i.test(code.slice(i, selector.lastIndex)) ? 'number' : 'name', selector.lastIndex);
    } else if (label === 'TOML' && section.test(code)) {
      emit('name', section.lastIndex);
    } else if (label === 'Bash' && shellVar.test(code)) {
      emit('name', shellVar.lastIndex);
    } else if (cFamily && directive.test(code)) {
      emit('keyword', directive.lastIndex);
    } else if (!hash && code.startsWith('/*', i)) {
      const end = code.indexOf('*/', i + 2);
      emit('comment', end < 0 ? code.length : end + 2);
    } else if (code.startsWith(hash ? '#' : sql ? '--' : '//', i)) {
      const end = code.indexOf('\n', i);
      emit('comment', end === -1 ? code.length : end);
    } else if (label === 'Rust' && ch === "'" && code[i + 2] !== "'" && /[a-z_]/i.test(code[i + 1] ?? '')) {
      i++; // A lifetime, not a character literal.
    } else if (ch === '"' || ch === "'" || (ch === '`' && backtick)) {
      const delimiter = code.startsWith(ch.repeat(3), i) && label !== 'JavaScript' && label !== 'TypeScript' ? ch.repeat(3) : ch;
      const end = quotedEnd(code, i, delimiter);
      emit(isKey(end) ? 'name' : 'string', end);
    } else {
      ident.lastIndex = number.lastIndex = i;
      const word = ident.exec(code)?.[0];
      if (word) {
        if (isKey(i + word.length)) emit(css ? 'keyword' : 'name', i + word.length);
        else if (keywords.has(sql || label === 'YAML' ? word.toLowerCase() : word)) emit('keyword', i + word.length);
        else if (code[i + word.length] === '(' || (label === 'Rust' && code[i + word.length] === '!') || (!sql && /^[A-Z]/.test(word))) emit('name', i + word.length);
        else i += word.length;
      } else if (number.test(code)) {
        emit('number', number.lastIndex);
      } else {
        i++;
      }
    }
  }
  if (start < code.length) tokens.push({ kind: 'plain', value: code.slice(start) });
  return tokens;
}
