export type MathVariant = 'normal' | 'bold' | 'double-struck' | 'script' | 'monospace';

export type MathMLNode =
  | { tag: 'mi' | 'mn' | 'mo' | 'mtext'; text: string; variant?: MathVariant }
  | { tag: 'mrow' | 'msqrt'; children: MathMLNode[] }
  | { tag: 'mfrac' | 'msup' | 'msub' | 'mover' | 'munder' | 'mroot'; children: [MathMLNode, MathMLNode] }
  | { tag: 'msubsup' | 'munderover'; children: [MathMLNode, MathMLNode, MathMLNode] }
  | { tag: 'mtable'; rows: MathMLNode[][] };

const MAX_TEX_LEN = 4096;
const MAX_DEPTH = 24;
const MAX_STEPS = 2048;

const GREEK: Record<string, string> = {
  alpha: 'α', beta: 'β', gamma: 'γ', delta: 'δ', epsilon: 'ϵ', varepsilon: 'ε',
  zeta: 'ζ', eta: 'η', theta: 'θ', vartheta: 'ϑ', iota: 'ι', kappa: 'κ',
  lambda: 'λ', mu: 'μ', nu: 'ν', xi: 'ξ', pi: 'π', varpi: 'ϖ', rho: 'ρ',
  varrho: 'ϱ', sigma: 'σ', varsigma: 'ς', tau: 'τ', upsilon: 'υ', phi: 'ϕ',
  varphi: 'φ', chi: 'χ', psi: 'ψ', omega: 'ω',
  Gamma: 'Γ', Delta: 'Δ', Theta: 'Θ', Lambda: 'Λ', Xi: 'Ξ', Pi: 'Π',
  Sigma: 'Σ', Upsilon: 'Υ', Phi: 'Φ', Psi: 'Ψ', Omega: 'Ω'
};

const OPERATORS: Record<string, string> = {
  sum: '∑', prod: '∏', coprod: '∐', int: '∫', iint: '∬', iiint: '∭', oint: '∮',
  bigcup: '⋃', bigcap: '⋂', bigoplus: '⨁', bigotimes: '⨂',
  partial: '∂', nabla: '∇', infty: '∞',
  approx: '≈', sim: '∼', simeq: '≃', cong: '≅', equiv: '≡',
  neq: '≠', ne: '≠', le: '≤', leq: '≤', ge: '≥', geq: '≥', ll: '≪', gg: '≫',
  times: '×', cdot: '⋅', div: '÷', pm: '±', mp: '∓', ast: '∗', star: '⋆', circ: '∘',
  oplus: '⊕', otimes: '⊗', odot: '⊙', dagger: '†', ddagger: '‡',
  to: '→', rightarrow: '→', leftarrow: '←', leftrightarrow: '↔',
  Rightarrow: '⇒', Leftarrow: '⇐', Leftrightarrow: '⇔', iff: '⟺', implies: '⟹',
  mapsto: '↦', longrightarrow: '⟶',
  in: '∈', notin: '∉', ni: '∋', subset: '⊂', subseteq: '⊆', supset: '⊃', supseteq: '⊇',
  cup: '∪', cap: '∩', setminus: '∖', emptyset: '∅', varnothing: '∅',
  forall: '∀', exists: '∃', nexists: '∄', neg: '¬', lnot: '¬', land: '∧', lor: '∨',
  wedge: '∧', vee: '∨', top: '⊤', bot: '⊥', perp: '⊥', parallel: '∥', mid: '∣',
  propto: '∝', angle: '∠', triangle: '△', square: '□',
  cdots: '⋯', ldots: '…', dots: '…', vdots: '⋮', ddots: '⋱',
  langle: '⟨', rangle: '⟩', lfloor: '⌊', rfloor: '⌋', lceil: '⌈', rceil: '⌉',
  vert: '|', Vert: '‖', '|': '‖', '{': '{', '}': '}',
  '%': '%', $: '$', _: '_', '&': '&', '#': '#'
};

const LARGE_OPS = new Set(['∑', '∏', '∐', '∫', '∬', '∭', '∮', '⋃', '⋂', '⨁', '⨂', 'lim', 'max', 'min', 'sup', 'inf', 'argmax', 'argmin']);

const IDENT_SYMBOLS: Record<string, string> = {
  ell: 'ℓ', hbar: 'ℏ', Re: 'ℜ', Im: 'ℑ', aleph: 'ℵ', wp: '℘'
};

const FUNCTIONS = new Set([
  'sin', 'cos', 'tan', 'cot', 'sec', 'csc', 'arcsin', 'arccos', 'arctan',
  'sinh', 'cosh', 'tanh', 'log', 'ln', 'exp', 'lim', 'limsup', 'liminf',
  'min', 'max', 'sup', 'inf', 'arg', 'argmax', 'argmin', 'det', 'dim',
  'Pr', 'gcd', 'lcm', 'mod', 'deg', 'ker', 'hom', 'rank', 'tr', 'Var', 'Cov'
]);

const ACCENTS: Record<string, string> = {
  hat: '^', widehat: '^', bar: '¯', overline: '¯', tilde: '~', widetilde: '~',
  vec: '→', dot: '˙', ddot: '¨', acute: '´', grave: '`'
};

const SPACERS = new Set([',', ';', ':', '!', ' ', 'quad', 'qquad', 'enspace', 'thinspace', 'medspace', 'thickspace']);

const VARIANT_CMDS: Record<string, MathVariant> = {
  mathrm: 'normal',
  operatorname: 'normal',
  mathbf: 'bold',
  boldsymbol: 'bold',
  bm: 'bold',
  mathbb: 'double-struck',
  mathcal: 'script',
  mathtt: 'monospace',
  mathit: 'normal'
};

const DOUBLE_STRUCK: Record<string, string> = {
  C: 'ℂ', H: 'ℍ', N: 'ℕ', P: 'ℙ', Q: 'ℚ', R: 'ℝ', Z: 'ℤ', E: '𝔼'
};

const MATRIX_DELIMS: Record<string, [string, string] | null> = {
  matrix: null,
  pmatrix: ['(', ')'],
  bmatrix: ['[', ']'],
  Bmatrix: ['{', '}'],
  vmatrix: ['|', '|'],
  Vmatrix: ['‖', '‖'],
  cases: ['{', ''],
  aligned: null,
  'align*': null,
  align: null
};

class TeXParser {
  private readonly src: string;
  private i = 0;
  private steps = 0;

  constructor(src: string) {
    this.src = src;
  }

  private tick(): boolean {
    return ++this.steps <= MAX_STEPS;
  }

  private skipWs() {
    while (this.i < this.src.length && /\s/.test(this.src[this.i])) this.i++;
  }

  private readCommand(): string | null {
    if (this.src[this.i] !== '\\') return null;
    this.i++;
    if (this.i >= this.src.length) return null;
    const ch = this.src[this.i];
    if (/[A-Za-z]/.test(ch)) {
      const start = this.i;
      while (this.i < this.src.length && /[A-Za-z*]/.test(this.src[this.i])) this.i++;
      return this.src.slice(start, this.i);
    }
    this.i++;
    return ch;
  }

  private readRawBraced(): string | null {
    this.skipWs();
    if (this.src[this.i] !== '{') return null;
    this.i++;
    let depth = 1;
    let out = '';
    while (this.i < this.src.length && depth > 0) {
      if (!this.tick()) return null;
      const ch = this.src[this.i++];
      if (ch === '\\' && this.i < this.src.length) {
        const next = this.src[this.i++];
        if ('{}$_%&# '.includes(next)) out += next;
        else return null;
        continue;
      }
      if (ch === '{') {
        depth++;
        out += ch;
      } else if (ch === '}') {
        depth--;
        if (depth > 0) out += ch;
      } else {
        out += ch;
      }
    }
    return depth === 0 ? out : null;
  }

  private readBracketArg(depth: number): MathMLNode | null {
    this.skipWs();
    if (this.src[this.i] !== '[') return null;
    this.i++;
    const items = this.parseSeq(depth + 1, ']');
    if (!items || this.src[this.i] !== ']') return null;
    this.i++;
    return items.length === 1 ? items[0] : { tag: 'mrow', children: items };
  }

  private readGroupOrAtom(depth: number): MathMLNode | null {
    if (depth > MAX_DEPTH || !this.tick()) return null;
    this.skipWs();
    if (this.i >= this.src.length) return null;
    if (this.src[this.i] === '{') {
      this.i++;
      const inner = this.parseSeq(depth + 1, '}');
      if (!inner || this.src[this.i] !== '}') return null;
      this.i++;
      return inner.length === 1 ? inner[0] : { tag: 'mrow', children: inner };
    }
    return this.parseAtom(depth + 1);
  }

  private readDelimiter(): string | null {
    this.skipWs();
    if (this.i >= this.src.length) return null;
    const ch = this.src[this.i];
    if (ch === '.') {
      this.i++;
      return '';
    }
    if ('()[]|/'.includes(ch)) {
      this.i++;
      return ch;
    }
    if (ch === '\\') {
      const cmd = this.readCommand();
      if (!cmd) return null;
      if (cmd in OPERATORS) return OPERATORS[cmd];
      return null;
    }
    return null;
  }

  private parseEnvironment(name: string, depth: number): MathMLNode | null {
    if (!(name in MATRIX_DELIMS) || depth > MAX_DEPTH) return null;
    const endMarker = `\\end{${name}}`;
    const endIdx = this.src.indexOf(endMarker, this.i);
    if (endIdx < 0) return null;
    const body = this.src.slice(this.i, endIdx);
    this.i = endIdx + endMarker.length;

    const rawRows = body.split(/\\\\/);
    const rows: MathMLNode[][] = [];
    for (const rawRow of rawRows) {
      if (!rawRow.trim() && rows.length > 0 && rawRow === rawRows.at(-1)) continue;
      const cells = rawRow.split('&');
      const rowNodes: MathMLNode[] = [];
      for (const cell of cells) {
        const sub = new TeXParser(cell.trim());
        const parsed = sub.parseAll(depth + 1);
        if (!parsed) return null;
        rowNodes.push(parsed.length === 1 ? parsed[0] : { tag: 'mrow', children: parsed });
      }
      rows.push(rowNodes);
    }
    if (!rows.length) return null;
    const table: MathMLNode = { tag: 'mtable', rows };
    const delims = MATRIX_DELIMS[name];
    if (!delims) return table;
    const children: MathMLNode[] = [];
    if (delims[0]) children.push({ tag: 'mo', text: delims[0] });
    children.push(table);
    if (delims[1]) children.push({ tag: 'mo', text: delims[1] });
    return { tag: 'mrow', children };
  }

  private parseAtom(depth: number): MathMLNode | null {
    if (depth > MAX_DEPTH || !this.tick()) return null;
    this.skipWs();
    if (this.i >= this.src.length) return null;
    const ch = this.src[this.i];

    if (ch === '{') {
      this.i++;
      const inner = this.parseSeq(depth + 1, '}');
      if (!inner || this.src[this.i] !== '}') return null;
      this.i++;
      return inner.length === 1 ? inner[0] : { tag: 'mrow', children: inner };
    }

    if (/[0-9]/.test(ch)) {
      const start = this.i;
      while (this.i < this.src.length && /[0-9.]/.test(this.src[this.i])) this.i++;
      return { tag: 'mn', text: this.src.slice(start, this.i) };
    }

    if (/[A-Za-z]/.test(ch)) {
      this.i++;
      return { tag: 'mi', text: ch };
    }

    if (ch === '\'') {
      let primes = '';
      while (this.src[this.i] === '\'') {
        primes += '′';
        this.i++;
      }
      return { tag: 'mo', text: primes };
    }

    if ('+-=<>,;:!()[]|/*.'.includes(ch)) {
      this.i++;
      return { tag: 'mo', text: ch === '-' ? '−' : ch };
    }

    if (ch === '\\') {
      const cmd = this.readCommand();
      if (!cmd) return null;
      if (SPACERS.has(cmd)) {
        return { tag: 'mtext', text: cmd === 'quad' ? '\u2001' : cmd === 'qquad' ? '\u2001\u2001' : '\u2009' };
      }
      if (cmd === 'left') {
        const open = this.readDelimiter();
        if (open === null) return null;
        const inner = this.parseSeq(depth + 1, '\\right');
        if (!inner) return null;
        const closeCmd = this.readCommand();
        if (closeCmd !== 'right') return null;
        const close = this.readDelimiter();
        if (close === null) return null;
        const children: MathMLNode[] = [];
        if (open) children.push({ tag: 'mo', text: open });
        children.push(...inner);
        if (close) children.push({ tag: 'mo', text: close });
        return { tag: 'mrow', children };
      }
      if (cmd === 'big' || cmd === 'Big' || cmd === 'bigg' || cmd === 'Bigg' || cmd === 'bigl' || cmd === 'bigr' || cmd === 'Bigl' || cmd === 'Bigr') {
        const delim = this.readDelimiter();
        if (delim === null) return null;
        return delim ? { tag: 'mo', text: delim } : { tag: 'mrow', children: [] };
      }
      if (cmd === 'frac' || cmd === 'dfrac' || cmd === 'tfrac') {
        const num = this.readGroupOrAtom(depth + 1);
        const den = this.readGroupOrAtom(depth + 1);
        if (!num || !den) return null;
        return { tag: 'mfrac', children: [num, den] };
      }
      if (cmd === 'binom') {
        const top = this.readGroupOrAtom(depth + 1);
        const bot = this.readGroupOrAtom(depth + 1);
        if (!top || !bot) return null;
        return {
          tag: 'mrow',
          children: [
            { tag: 'mo', text: '(' },
            { tag: 'mtable', rows: [[top], [bot]] },
            { tag: 'mo', text: ')' }
          ]
        };
      }
      if (cmd === 'sqrt') {
        const root = this.readBracketArg(depth + 1);
        const body = this.readGroupOrAtom(depth + 1);
        if (!body) return null;
        return root ? { tag: 'mroot', children: [body, root] } : { tag: 'msqrt', children: [body] };
      }
      if (cmd === 'text' || cmd === 'textrm' || cmd === 'textbf' || cmd === 'textit') {
        const raw = this.readRawBraced();
        if (raw === null) return null;
        return { tag: 'mtext', text: raw, variant: cmd === 'textbf' ? 'bold' : undefined };
      }
      if (cmd in VARIANT_CMDS) {
        const variant = VARIANT_CMDS[cmd];
        const raw = this.readRawBraced();
        if (raw !== null) {
          if (variant === 'double-struck' && raw.length === 1 && DOUBLE_STRUCK[raw]) {
            return { tag: 'mi', text: DOUBLE_STRUCK[raw], variant: 'normal' };
          }
          return { tag: cmd === 'operatorname' ? 'mo' : 'mi', text: raw, variant };
        }
        const single = this.readGroupOrAtom(depth + 1);
        if (!single) return null;
        if (single.tag === 'mi' && variant === 'double-struck' && DOUBLE_STRUCK[single.text]) {
          return { tag: 'mi', text: DOUBLE_STRUCK[single.text], variant: 'normal' };
        }
        return single.tag === 'mi' || single.tag === 'mn' || single.tag === 'mtext'
          ? { ...single, variant }
          : single;
      }
      if (cmd in ACCENTS) {
        const base = this.readGroupOrAtom(depth + 1);
        if (!base) return null;
        return { tag: 'mover', children: [base, { tag: 'mo', text: ACCENTS[cmd] }] };
      }
      if (cmd === 'underline') {
        const base = this.readGroupOrAtom(depth + 1);
        if (!base) return null;
        return { tag: 'munder', children: [base, { tag: 'mo', text: '_' }] };
      }
      if (cmd === 'begin') {
        const env = this.readRawBraced();
        if (!env) return null;
        return this.parseEnvironment(env, depth + 1);
      }
      if (cmd === 'displaystyle' || cmd === 'textstyle' || cmd === 'limits' || cmd === 'nolimits') {
        return { tag: 'mrow', children: [] };
      }
      if (cmd in GREEK) return { tag: 'mi', text: GREEK[cmd] };
      if (cmd in IDENT_SYMBOLS) return { tag: 'mi', text: IDENT_SYMBOLS[cmd] };
      if (cmd in OPERATORS) return { tag: 'mo', text: OPERATORS[cmd] };
      if (FUNCTIONS.has(cmd)) return { tag: 'mi', text: cmd, variant: 'normal' };
      return null;
    }

    return null;
  }

  private parseScripted(depth: number): MathMLNode | null {
    const base = this.parseAtom(depth);
    if (!base) return null;
    let sub: MathMLNode | null = null;
    let sup: MathMLNode | null = null;
    while (true) {
      this.skipWs();
      const ch = this.src[this.i];
      if (ch === '_' && !sub) {
        this.i++;
        sub = this.readGroupOrAtom(depth + 1);
        if (!sub) return null;
      } else if (ch === '^' && !sup) {
        this.i++;
        sup = this.readGroupOrAtom(depth + 1);
        if (!sup) return null;
      } else {
        break;
      }
    }
    const isLargeOp = (base.tag === 'mo' || base.tag === 'mi') && LARGE_OPS.has(base.text);
    if (sub && sup) {
      return { tag: isLargeOp ? 'munderover' : 'msubsup', children: [base, sub, sup] };
    }
    if (sub) {
      return { tag: isLargeOp ? 'munder' : 'msub', children: [base, sub] };
    }
    if (sup) {
      return { tag: isLargeOp ? 'mover' : 'msup', children: [base, sup] };
    }
    return base;
  }

  private parseSeq(depth: number, stop?: '}' | ']' | '\\right'): MathMLNode[] | null {
    const nodes: MathMLNode[] = [];
    while (this.i < this.src.length) {
      if (!this.tick()) return null;
      this.skipWs();
      if (this.i >= this.src.length) break;
      if (stop === '}' && this.src[this.i] === '}') break;
      if (stop === ']' && this.src[this.i] === ']') break;
      if (stop === '\\right' && this.src.startsWith('\\right', this.i) && !/[A-Za-z]/.test(this.src[this.i + 6] ?? '')) {
        break;
      }
      if (!stop && (this.src[this.i] === '}' || this.src[this.i] === '&')) return null;
      const node = this.parseScripted(depth);
      if (!node) return null;
      if (!(node.tag === 'mrow' && node.children.length === 0)) {
        nodes.push(node);
      }
    }
    return nodes;
  }

  parseAll(depth = 0): MathMLNode[] | null {
    const seq = this.parseSeq(depth);
    if (!seq) return null;
    this.skipWs();
    if (this.i !== this.src.length) return null;
    return seq;
  }
}

/**
 * Soundness-first bounded TeX-to-MathML parser.
 * Returns null if any command or syntax is unrecognized so callers fall back to exact TeX source.
 */
export function parseTeXToMathML(tex: string): MathMLNode[] | null {
  const trimmed = tex.trim();
  if (!trimmed || trimmed.length > MAX_TEX_LEN) return null;
  const parser = new TeXParser(trimmed);
  const nodes = parser.parseAll(0);
  if (!nodes || nodes.length === 0) return null;
  return nodes;
}
