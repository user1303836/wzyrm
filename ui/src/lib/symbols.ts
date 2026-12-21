export type SymbolForm = 'squared' | 'rounded';

export const SYMBOL_CATEGORIES = [
  'Audio & Studio',
  'Visual & Media',
  'Reading & Notes',
  'Code & Systems',
  'Structure & Archive'
] as const;

export type SymbolCategory = (typeof SYMBOL_CATEGORIES)[number];

export const ROW_TINT_IDS = [
  'amber',
  'coral',
  'sage',
  'teal',
  'sky',
  'violet',
  'rose'
] as const;

export type RowTintId = (typeof ROW_TINT_IDS)[number];

export interface RowTintOption {
  id: RowTintId | null;
  label: string;
}

export const ROW_TINTS: readonly RowTintOption[] = [
  { id: null, label: 'Monochrome' },
  { id: 'amber', label: 'Amber' },
  { id: 'coral', label: 'Coral' },
  { id: 'sage', label: 'Sage' },
  { id: 'teal', label: 'Teal' },
  { id: 'sky', label: 'Sky' },
  { id: 'violet', label: 'Violet' },
  { id: 'rose', label: 'Rose' }
];

export type SymbolShape =
  | {
      tag: 'path';
      d: string;
      strokeWidth?: number;
      strokeLinecap?: 'butt' | 'round' | 'square';
      strokeLinejoin?: 'miter' | 'round' | 'bevel';
      fill?: string;
      stroke?: string;
      opacity?: number;
    }
  | {
      tag: 'rect';
      x: number;
      y: number;
      width: number;
      height: number;
      rx?: number;
      strokeWidth?: number;
      fill?: string;
      stroke?: string;
      opacity?: number;
    }
  | {
      tag: 'circle';
      cx: number;
      cy: number;
      r: number;
      strokeWidth?: number;
      fill?: string;
      stroke?: string;
      opacity?: number;
    }
  | {
      tag: 'ellipse';
      cx: number;
      cy: number;
      rx: number;
      ry: number;
      transform?: string;
      strokeWidth?: number;
      fill?: string;
      stroke?: string;
      opacity?: number;
    };

export interface SymbolDef {
  id: string;
  name: string;
  category: SymbolCategory | 'Default Channel' | 'Default Category';
  form: SymbolForm;
  keywords: string;
  shapes: readonly SymbolShape[];
}

export const DEFAULT_CHANNEL_SYMBOL_ID = 'chan-def-chamfer';
export const DEFAULT_CATEGORY_SYMBOL_ID = 'cat-def-folder';
export const SCRATCHPAD_SYMBOL_ID = 'tray-inbox';

export const DEFAULT_CHANNEL_SYMBOL: SymbolDef = {
  id: DEFAULT_CHANNEL_SYMBOL_ID,
  name: 'Chamfered Slot',
  category: 'Default Channel',
  form: 'squared',
  keywords: 'default channel slot',
  shapes: [
    {
      tag: 'path',
      d: 'M4.6 2.75h6.8l1.85 1.85v6.8l-1.85 1.85H4.6l-1.85-1.85V4.6Z',
      strokeWidth: 1.15,
      strokeLinejoin: 'miter'
    },
    {
      tag: 'path',
      d: 'M5.75 8h4.5',
      strokeWidth: 1.15,
      strokeLinecap: 'square',
      opacity: 0.65
    }
  ]
};

export const DEFAULT_CATEGORY_SYMBOL: SymbolDef = {
  id: DEFAULT_CATEGORY_SYMBOL_ID,
  name: 'Arch Folder',
  category: 'Default Category',
  form: 'squared',
  keywords: 'default category folder',
  shapes: [
    {
      tag: 'path',
      d: 'M1.75 3.75h4.35l1.3 1.65h6.85v7.1H1.75Z',
      strokeWidth: 1.2,
      strokeLinejoin: 'miter'
    }
  ]
};

export const SYMBOLS: readonly SymbolDef[] = [
  // Audio & Studio (4 squared, 4 rounded)
  {
    id: 'matrix-pads',
    name: 'Matrix Pads',
    category: 'Audio & Studio',
    form: 'squared',
    keywords: 'drums pads sampler grid ableton beats perc',
    shapes: [
      { tag: 'rect', x: 2, y: 2, width: 4.85, height: 4.85, rx: 0.4, strokeWidth: 1.2 },
      { tag: 'rect', x: 9.15, y: 2, width: 4.85, height: 4.85, rx: 0.4, strokeWidth: 1.2 },
      { tag: 'rect', x: 2, y: 9.15, width: 4.85, height: 4.85, rx: 0.4, strokeWidth: 1.2 },
      { tag: 'rect', x: 9.15, y: 9.15, width: 4.85, height: 4.85, rx: 0.4, strokeWidth: 1.2 },
      { tag: 'rect', x: 10.6, y: 10.6, width: 1.95, height: 1.95, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 3.65, cy: 3.65, r: 0.6, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'waveform-rack',
    name: 'Waveform Rack',
    category: 'Audio & Studio',
    form: 'squared',
    keywords: 'audio fx spectrum eq dsp sound studio module',
    shapes: [
      { tag: 'rect', x: 1.5, y: 2.75, width: 13, height: 10.5, rx: 0.6, strokeWidth: 1.2 },
      { tag: 'path', d: 'M4.25 7.1v1.8M6.1 5.3v5.4M8 4.25v7.5M9.9 5.9v4.2M11.75 7.2v1.6', strokeWidth: 1.25, strokeLinecap: 'butt' },
      { tag: 'circle', cx: 2.75, cy: 4.25, r: 0.55, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 13.25, cy: 4.25, r: 0.55, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'tape-reel',
    name: 'Tape Cartridge',
    category: 'Audio & Studio',
    form: 'squared',
    keywords: 'cassette tape analog master recording lo-fi deck',
    shapes: [
      { tag: 'rect', x: 1.5, y: 3, width: 13, height: 10, rx: 0.6, strokeWidth: 1.2 },
      { tag: 'path', d: 'M4.1 13L5.15 10.75h5.7L11.9 13', strokeWidth: 1.15, strokeLinejoin: 'miter' },
      { tag: 'circle', cx: 5.25, cy: 7.2, r: 1.6, strokeWidth: 1.15 },
      { tag: 'circle', cx: 10.75, cy: 7.2, r: 1.6, strokeWidth: 1.15 },
      { tag: 'circle', cx: 5.25, cy: 7.2, r: 0.55, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 10.75, cy: 7.2, r: 0.55, fill: 'currentColor', stroke: 'none' },
      { tag: 'path', d: 'M6.85 7.2h2.3', strokeWidth: 1.1 }
    ]
  },
  {
    id: 'step-lanes',
    name: 'Step Sequencer',
    category: 'Audio & Studio',
    form: 'squared',
    keywords: 'midi piano roll pattern sequence arrangement notes',
    shapes: [
      { tag: 'path', d: 'M1.75 3.6h12.5M1.75 8h12.5M1.75 12.4h12.5', strokeWidth: 0.9, opacity: 0.3 },
      { tag: 'rect', x: 1.75, y: 2.35, width: 4.4, height: 2.5, fill: 'currentColor', stroke: 'none' },
      { tag: 'rect', x: 8.65, y: 2.55, width: 3.1, height: 2.1, strokeWidth: 1.15 },
      { tag: 'rect', x: 4.85, y: 6.95, width: 4.6, height: 2.1, strokeWidth: 1.15 },
      { tag: 'rect', x: 11.6, y: 6.75, width: 2.65, height: 2.5, fill: 'currentColor', stroke: 'none' },
      { tag: 'rect', x: 2.2, y: 11.35, width: 2.4, height: 2.1, strokeWidth: 1.15 },
      { tag: 'rect', x: 6.75, y: 11.15, width: 6.25, height: 2.5, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'rotary-dial',
    name: 'Synth Dial',
    category: 'Audio & Studio',
    form: 'rounded',
    keywords: 'knob instrument synth parameter cutoff filter',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8.6, r: 4.75, strokeWidth: 1.25 },
      { tag: 'path', d: 'M8 8.6L10.6 6', strokeWidth: 1.35, strokeLinecap: 'round' },
      { tag: 'circle', cx: 8, cy: 8.6, r: 0.95, fill: 'currentColor', stroke: 'none' },
      { tag: 'path', d: 'M8 1.5v1.1M3.2 3.7l.8.8M12.8 3.7l-.8.8M1.7 8.6h1M13.3 8.6h1', strokeWidth: 1.15, strokeLinecap: 'round' }
    ]
  },
  {
    id: 'sound-ripple',
    name: 'Soundwave',
    category: 'Audio & Studio',
    form: 'rounded',
    keywords: 'field recordings voice acoustic mic broadcast audio',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8, r: 1.45, fill: 'currentColor', stroke: 'none' },
      { tag: 'path', d: 'M5.45 5.45a3.6 3.6 0 0 0 0 5.1M10.55 5.45a3.6 3.6 0 0 1 0 5.1', strokeWidth: 1.25, strokeLinecap: 'round' },
      { tag: 'path', d: 'M3.35 3.35a6.55 6.55 0 0 0 0 9.3M12.65 3.35a6.55 6.55 0 0 1 0 9.3', strokeWidth: 1.2, strokeLinecap: 'round' }
    ]
  },
  {
    id: 'resonance-loop',
    name: 'Groove Loop',
    category: 'Audio & Studio',
    form: 'rounded',
    keywords: 'cycle groove swing infinity continuous modulation lfo',
    shapes: [
      {
        tag: 'path',
        d: 'M8 8C6.7 5.45 5.65 4.75 4.4 4.75a3.25 3.25 0 0 0 0 6.5c1.25 0 2.3-.7 3.6-3.25 1.3-2.55 2.35-3.25 3.6-3.25a3.25 3.25 0 0 1 0 6.5c-1.25 0-2.3-.7-3.6-3.25Z',
        strokeWidth: 1.25,
        strokeLinecap: 'round',
        strokeLinejoin: 'round'
      },
      { tag: 'circle', cx: 4.35, cy: 8, r: 0.85, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 11.65, cy: 8, r: 0.85, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'vinyl-disc',
    name: 'Pressing Disc',
    category: 'Audio & Studio',
    form: 'rounded',
    keywords: 'vinyl record album samples wax track',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8, r: 6, strokeWidth: 1.25 },
      { tag: 'circle', cx: 8, cy: 8, r: 2.1, strokeWidth: 1.15 },
      { tag: 'circle', cx: 8, cy: 8, r: 0.7, fill: 'currentColor', stroke: 'none' },
      { tag: 'path', d: 'M4.25 8A3.75 3.75 0 0 1 8 4.25M11.75 8A3.75 3.75 0 0 1 8 11.75', strokeWidth: 1.15, strokeLinecap: 'round' }
    ]
  },

  // Visual & Media (4 squared, 4 rounded)
  {
    id: 'film-frame',
    name: 'Motion Frame',
    category: 'Visual & Media',
    form: 'squared',
    keywords: 'video clip cinema film animation reel shot',
    shapes: [
      { tag: 'rect', x: 1.75, y: 2.75, width: 12.5, height: 10.5, rx: 0.5, strokeWidth: 1.2 },
      { tag: 'path', d: 'M4.25 2.75v10.5M11.75 2.75v10.5M1.75 6h2.5M1.75 10h2.5M11.75 6h2.5M11.75 10h2.5', strokeWidth: 1.1 },
      { tag: 'path', d: 'M6.8 6.05L10.15 8L6.8 9.95Z', fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'swatch-grid',
    name: 'Swatch Sheet',
    category: 'Visual & Media',
    form: 'squared',
    keywords: 'design layout typography moodboard color palette grid',
    shapes: [
      { tag: 'rect', x: 2, y: 2, width: 12, height: 12, rx: 0.4, strokeWidth: 1.2 },
      { tag: 'path', d: 'M7.15 2v12M2 8.35h5.15M7.15 6.35H14', strokeWidth: 1.15 },
      { tag: 'rect', x: 8.5, y: 3.35, width: 4.15, height: 1.7, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 4.6, cy: 11.15, r: 0.85, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'schematic-frame',
    name: 'Draft Frame',
    category: 'Visual & Media',
    form: 'squared',
    keywords: 'architecture wireframe cad blueprint spec diagram',
    shapes: [
      { tag: 'rect', x: 2, y: 2, width: 12, height: 12, rx: 0.3, strokeWidth: 1.15 },
      { tag: 'path', d: 'M8 3.6v2.65M8 9.75v2.65M3.6 8h2.65M9.75 8h2.65', strokeWidth: 1.1, opacity: 0.55 },
      { tag: 'rect', x: 6.25, y: 6.25, width: 3.5, height: 3.5, strokeWidth: 1.2 },
      { tag: 'rect', x: 2, y: 2, width: 1.7, height: 1.7, fill: 'currentColor', stroke: 'none' },
      { tag: 'rect', x: 12.3, y: 12.3, width: 1.7, height: 1.7, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'iso-cube',
    name: '3D Module',
    category: 'Visual & Media',
    form: 'squared',
    keywords: '3d shader mesh blender object geometry cube',
    shapes: [
      { tag: 'path', d: 'M8 1.85L13.5 5v6L8 14.15 2.5 11V5Z', strokeWidth: 1.2, strokeLinejoin: 'miter' },
      { tag: 'path', d: 'M8 8V14.15M8 8L13.5 5M8 8L2.5 5', strokeWidth: 1.15 },
      { tag: 'path', d: 'M8 3.85L9.85 4.95L8 6.05L6.15 4.95Z', fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'optics-lens',
    name: 'Optical Lens',
    category: 'Visual & Media',
    form: 'rounded',
    keywords: 'camera photo aperture photography shutter lens',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8, r: 6, strokeWidth: 1.25 },
      { tag: 'circle', cx: 8, cy: 8, r: 2.2, strokeWidth: 1.15 },
      {
        tag: 'path',
        d: 'M8 2L9.75 6.2M13.2 5L9.9 7.85M13.2 11L8.15 10.2M8 14L6.25 9.8M2.8 11L6.1 8.15M2.8 5L7.85 5.8',
        strokeWidth: 1.1,
        strokeLinecap: 'round'
      }
    ]
  },
  {
    id: 'eye-inspo',
    name: 'Reference Eye',
    category: 'Visual & Media',
    form: 'rounded',
    keywords: 'inspo look vision visual art direction curation',
    shapes: [
      {
        tag: 'path',
        d: 'M1.5 8C3.15 4.9 5.35 3.65 8 3.65s4.85 1.25 6.5 4.35c-1.65 3.1-3.85 4.35-6.5 4.35S3.15 11.1 1.5 8Z',
        strokeWidth: 1.25,
        strokeLinejoin: 'round'
      },
      { tag: 'circle', cx: 8, cy: 8, r: 2.3, strokeWidth: 1.15 },
      { tag: 'circle', cx: 8, cy: 8, r: 0.95, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'bloom-form',
    name: 'Organic Bloom',
    category: 'Visual & Media',
    form: 'rounded',
    keywords: 'art creative nature botanical craft brand pattern',
    shapes: [
      {
        tag: 'path',
        d: 'M8 7.5C6.35 5.75 6.35 3.15 8 2c1.65 1.15 1.65 3.75 0 5.5ZM8 8.5c1.65 1.75 1.65 4.35 0 5.5-1.65-1.15-1.65-3.75 0-5.5ZM7.5 8C5.75 6.35 3.15 6.35 2 8c1.15 1.65 3.75 1.65 5.5 0ZM8.5 8c1.75 1.65 4.35 1.65 5.5 0-1.15-1.65-3.75-1.65-5.5 0Z',
        strokeWidth: 1.15,
        strokeLinejoin: 'round'
      },
      { tag: 'circle', cx: 8, cy: 8, r: 1.15, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'droplet-ink',
    name: 'Pigment Drop',
    category: 'Visual & Media',
    form: 'rounded',
    keywords: 'color paint ink texture liquid tone dye',
    shapes: [
      { tag: 'path', d: 'M8 2C8 2 3.25 7.1 3.25 10.1a4.75 4.75 0 0 0 9.5 0C12.75 7.1 8 2 8 2Z', strokeWidth: 1.25, strokeLinejoin: 'round' },
      { tag: 'path', d: 'M5.6 10.15a2.45 2.45 0 0 0 2.4 2.25', strokeWidth: 1.15, strokeLinecap: 'round' },
      { tag: 'circle', cx: 8, cy: 8.15, r: 0.9, fill: 'currentColor', stroke: 'none' }
    ]
  },

  // Reading & Notes (4 squared, 4 rounded)
  {
    id: 'bookshelf',
    name: 'Bookshelf',
    category: 'Reading & Notes',
    form: 'squared',
    keywords: 'books library reading essays literature catalog',
    shapes: [
      { tag: 'path', d: 'M1.65 13.75h12.7', strokeWidth: 1.25, strokeLinecap: 'square' },
      { tag: 'rect', x: 2.4, y: 2.5, width: 2.9, height: 11.25, strokeWidth: 1.15 },
      { tag: 'path', d: 'M2.4 4.85h2.9', strokeWidth: 1.05 },
      { tag: 'rect', x: 6.55, y: 4.6, width: 2.9, height: 9.15, strokeWidth: 1.15 },
      { tag: 'path', d: 'M6.55 6.95h2.9', strokeWidth: 1.05 },
      { tag: 'rect', x: 10.7, y: 3.2, width: 2.9, height: 10.55, strokeWidth: 1.15 },
      { tag: 'path', d: 'M10.7 11.45h2.9', strokeWidth: 1.05 }
    ]
  },
  {
    id: 'index-card',
    name: 'Index Card',
    category: 'Reading & Notes',
    form: 'squared',
    keywords: 'zettelkasten notes slipbox card research filing',
    shapes: [
      { tag: 'path', d: 'M1.85 4.35h4.35l1-1.6h6.95v10.5H1.85Z', strokeWidth: 1.2, strokeLinejoin: 'miter' },
      { tag: 'path', d: 'M1.85 6.5h12.3', strokeWidth: 1.1 },
      { tag: 'path', d: 'M4.1 9h7.8M4.1 11.2h5.1', strokeWidth: 1.15, strokeLinecap: 'square' },
      { tag: 'circle', cx: 11.8, cy: 4.65, r: 0.65, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'ledger-page',
    name: 'Manuscript',
    category: 'Reading & Notes',
    form: 'squared',
    keywords: 'document paper article draft writing markdown',
    shapes: [
      { tag: 'path', d: 'M2.85 1.85h6.75L13.15 5.4v8.75H2.85Z', strokeWidth: 1.2, strokeLinejoin: 'miter' },
      { tag: 'path', d: 'M9.6 1.85V5.4h3.55', strokeWidth: 1.15, strokeLinejoin: 'miter' },
      { tag: 'path', d: 'M5.35 1.85v12.3', strokeWidth: 1, opacity: 0.4 },
      { tag: 'path', d: 'M7.1 7.65h4.1M7.1 9.85h4.1M7.1 12.05h2.5', strokeWidth: 1.15, strokeLinecap: 'square' }
    ]
  },
  {
    id: 'checklist-tile',
    name: 'Task Ledger',
    category: 'Reading & Notes',
    form: 'squared',
    keywords: 'todo tasks checklist plan sprint milestones',
    shapes: [
      { tag: 'rect', x: 2, y: 2, width: 12, height: 12, rx: 0.5, strokeWidth: 1.2 },
      { tag: 'rect', x: 3.9, y: 4.35, width: 2.55, height: 2.55, fill: 'currentColor', stroke: 'none' },
      { tag: 'path', d: 'M8.1 5.65h3.9', strokeWidth: 1.2, strokeLinecap: 'square' },
      { tag: 'rect', x: 4.15, y: 9.1, width: 2.1, height: 2.1, strokeWidth: 1.15 },
      { tag: 'path', d: 'M8.1 10.15h3.9', strokeWidth: 1.2, strokeLinecap: 'square' }
    ]
  },
  {
    id: 'beacon-idea',
    name: 'Idea Beacon',
    category: 'Reading & Notes',
    form: 'rounded',
    keywords: 'lightbulb spark thought brainstorm concept insight',
    shapes: [
      {
        tag: 'path',
        d: 'M5.45 10.25a3.75 3.75 0 1 1 5.1 0c-.5.45-.75 1-.75 1.55H6.2c0-.55-.25-1.1-.75-1.55Z',
        strokeWidth: 1.2,
        strokeLinejoin: 'round'
      },
      { tag: 'path', d: 'M6.35 13.75h3.3', strokeWidth: 1.25, strokeLinecap: 'round' },
      { tag: 'circle', cx: 8, cy: 7.25, r: 0.95, fill: 'currentColor', stroke: 'none' },
      { tag: 'path', d: 'M8 1.35v.9M3.15 3.35l.65.65M12.85 3.35l-.65.65', strokeWidth: 1.15, strokeLinecap: 'round' }
    ]
  },
  {
    id: 'quote-bubble',
    name: 'Dialogue Quote',
    category: 'Reading & Notes',
    form: 'rounded',
    keywords: 'quotes excerpt conversation threads chat comment',
    shapes: [
      {
        tag: 'path',
        d: 'M8 2.25c3.4 0 6.1 2.2 6.1 5S11.4 12.25 8 12.25c-.85 0-1.65-.14-2.38-.4L2.6 13.5l.88-2.6A4.6 4.6 0 0 1 1.9 7.25c0-2.8 2.7-5 6.1-5Z',
        strokeWidth: 1.25,
        strokeLinejoin: 'round'
      },
      {
        tag: 'path',
        d: 'M5.75 6.5h1.25v1.25l-.65.95M9 6.5h1.25v1.25l-.65.95',
        strokeWidth: 1.15,
        strokeLinecap: 'round',
        strokeLinejoin: 'round'
      }
    ]
  },
  {
    id: 'orbit-journal',
    name: 'Daily Orbit',
    category: 'Reading & Notes',
    form: 'rounded',
    keywords: 'journal diary log moon nightly reflection habit',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8, r: 5.55, strokeWidth: 1.15, opacity: 0.55 },
      { tag: 'path', d: 'M9.35 5.05a3.05 3.05 0 1 0 0 5.9 2.35 2.35 0 0 1 0-5.9Z', strokeWidth: 1.2, strokeLinejoin: 'round' },
      { tag: 'circle', cx: 11.95, cy: 4.05, r: 1.25, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'quill-scroll',
    name: 'Folio Scroll',
    category: 'Reading & Notes',
    form: 'rounded',
    keywords: 'writing notes manifesto archive letters script',
    shapes: [
      { tag: 'path', d: 'M4.45 13.75a2.1 2.1 0 0 1-2.1-2.1v-7.3a2.1 2.1 0 0 1 4.2 0v7.3a2.1 2.1 0 0 1-2.1 2.1Z', strokeWidth: 1.2 },
      { tag: 'path', d: 'M4.45 2.25h7.1a2.1 2.1 0 0 1 2.1 2.1v7.1a2.3 2.3 0 0 1-2.3 2.3H4.45', strokeWidth: 1.2, strokeLinecap: 'round' },
      { tag: 'path', d: 'M8.6 6h2.8M8.6 8.5h2.8M8.6 11h1.7', strokeWidth: 1.15, strokeLinecap: 'round' }
    ]
  },

  // Code & Systems (4 squared, 4 rounded)
  {
    id: 'code-tile',
    name: 'Code Tile',
    category: 'Code & Systems',
    form: 'squared',
    keywords: 'terminal cli shell dev engineering snippets script',
    shapes: [
      { tag: 'rect', x: 1.75, y: 2.5, width: 12.5, height: 11, rx: 0.5, strokeWidth: 1.2 },
      { tag: 'path', d: 'M1.75 5.25h12.5', strokeWidth: 1.1 },
      { tag: 'circle', cx: 3.45, cy: 3.85, r: 0.55, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 5.2, cy: 3.85, r: 0.55, fill: 'currentColor', stroke: 'none' },
      { tag: 'path', d: 'M4.1 7.6L6.15 9.25L4.1 10.9', strokeWidth: 1.25, strokeLinecap: 'square', strokeLinejoin: 'miter' },
      { tag: 'rect', x: 7.65, y: 10.05, width: 3.75, height: 1.25, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'circuit-chip',
    name: 'Processor Tile',
    category: 'Code & Systems',
    form: 'squared',
    keywords: 'cpu hardware silicon embedded dsp firmware chip',
    shapes: [
      { tag: 'rect', x: 4, y: 4, width: 8, height: 8, rx: 0.35, strokeWidth: 1.2 },
      { tag: 'rect', x: 6.35, y: 6.35, width: 3.3, height: 3.3, strokeWidth: 1.1 },
      { tag: 'path', d: 'M6 1.75V4M10 1.75V4M6 12v2.25M10 12v2.25M1.75 6H4M1.75 10H4M12 6h2.25M12 10h2.25', strokeWidth: 1.2, strokeLinecap: 'butt' },
      { tag: 'circle', cx: 5.25, cy: 5.25, r: 0.5, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'canister-db',
    name: 'Data Canister',
    category: 'Code & Systems',
    form: 'squared',
    keywords: 'database server storage rack infra homelab backup',
    shapes: [
      { tag: 'rect', x: 2, y: 2.25, width: 12, height: 5, rx: 0.45, strokeWidth: 1.2 },
      { tag: 'rect', x: 2, y: 8.75, width: 12, height: 5, rx: 0.45, strokeWidth: 1.2 },
      { tag: 'circle', cx: 4.35, cy: 4.75, r: 0.85, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 4.35, cy: 11.25, r: 0.85, fill: 'currentColor', stroke: 'none' },
      { tag: 'path', d: 'M7.1 4.75h4.65M7.1 11.25h4.65', strokeWidth: 1.2, strokeLinecap: 'square' }
    ]
  },
  {
    id: 'patch-plug',
    name: 'Patch Plug',
    category: 'Code & Systems',
    form: 'squared',
    keywords: 'plugin extension integration connector tool api vst',
    shapes: [
      { tag: 'path', d: 'M5.75 1.85V5M10.25 1.85V5', strokeWidth: 1.25, strokeLinecap: 'square' },
      { tag: 'path', d: 'M3.5 5h9v3.6a1 1 0 0 1-1 1H4.5a1 1 0 0 1-1-1Z', strokeWidth: 1.2, strokeLinejoin: 'miter' },
      { tag: 'path', d: 'M5.6 7.3h4.8', strokeWidth: 1.1, opacity: 0.65 },
      { tag: 'rect', x: 6.5, y: 9.6, width: 3, height: 2.1, strokeWidth: 1.15 },
      { tag: 'path', d: 'M8 11.7v2.55', strokeWidth: 1.25, strokeLinecap: 'square' }
    ]
  },
  {
    id: 'globe-net',
    name: 'Web Meridian',
    category: 'Code & Systems',
    form: 'rounded',
    keywords: 'web internet browser sites domains network cloud',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8, r: 6, strokeWidth: 1.25 },
      { tag: 'ellipse', cx: 8, cy: 8, rx: 2.75, ry: 6, strokeWidth: 1.15 },
      { tag: 'path', d: 'M2 8h12', strokeWidth: 1.15 },
      { tag: 'path', d: 'M3.25 4.8h9.5M3.25 11.2h9.5', strokeWidth: 1, opacity: 0.55 }
    ]
  },
  {
    id: 'radar-beacon',
    name: 'Signal Beacon',
    category: 'Code & Systems',
    form: 'rounded',
    keywords: 'telemetry monitor scan alerts pulse feed discovery',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8, r: 6, strokeWidth: 1.25 },
      { tag: 'circle', cx: 8, cy: 8, r: 2.95, strokeWidth: 1.05, opacity: 0.5 },
      { tag: 'path', d: 'M8 8L12.1 3.9', strokeWidth: 1.25, strokeLinecap: 'round' },
      { tag: 'circle', cx: 8, cy: 8, r: 0.85, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 10.45, cy: 9.95, r: 1.05, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'link-chain',
    name: 'Hyperlink',
    category: 'Code & Systems',
    form: 'rounded',
    keywords: 'url bookmarks references api web links clippings',
    shapes: [
      { tag: 'path', d: 'M8.8 5.2l1.35-1.35a2.45 2.45 0 1 1 3.45 3.45l-1.75 1.75a2.45 2.45 0 0 1-3.45 0', strokeWidth: 1.25, strokeLinecap: 'round' },
      { tag: 'path', d: 'M7.2 10.8L5.85 12.15a2.45 2.45 0 1 1-3.45-3.45l1.75-1.75a2.45 2.45 0 0 1 3.45 0', strokeWidth: 1.25, strokeLinecap: 'round' }
    ]
  },
  {
    id: 'atom-agent',
    name: 'Agent Node',
    category: 'Code & Systems',
    form: 'rounded',
    keywords: 'ai llm prompts bot automation agent workflow',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8, r: 1.25, fill: 'currentColor', stroke: 'none' },
      { tag: 'ellipse', cx: 8, cy: 8, rx: 6.05, ry: 2.6, transform: 'rotate(38 8 8)', strokeWidth: 1.15 },
      { tag: 'ellipse', cx: 8, cy: 8, rx: 6.05, ry: 2.6, transform: 'rotate(-38 8 8)', strokeWidth: 1.15 },
      { tag: 'circle', cx: 12.55, cy: 5.05, r: 0.85, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 3.45, cy: 10.95, r: 0.85, fill: 'currentColor', stroke: 'none' }
    ]
  },

  // Structure & Archive (4 squared, 4 rounded)
  {
    id: 'arch-folder',
    name: 'Project Folder',
    category: 'Structure & Archive',
    form: 'squared',
    keywords: 'folder projects directory workspace category group',
    shapes: [
      { tag: 'path', d: 'M1.75 3.25h4.55l1.35 1.75h6.6v7.75H1.75Z', strokeWidth: 1.2, strokeLinejoin: 'miter' },
      { tag: 'path', d: 'M1.75 7.1h12.5', strokeWidth: 1.05, opacity: 0.45 },
      { tag: 'circle', cx: 3.75, cy: 5.2, r: 0.6, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'tray-inbox',
    name: 'Capture Tray',
    category: 'Structure & Archive',
    form: 'squared',
    keywords: 'inbox scratchpad triage drop incoming queue',
    shapes: [
      { tag: 'path', d: 'M2 8.5h3.4l1.1 1.7h3l1.1-1.7H14M2 8.5v4.65h12V8.5L12.6 4.25H3.4Z', strokeWidth: 1.2, strokeLinejoin: 'miter' },
      { tag: 'path', d: 'M8 2.1v4.4M6.35 4.95L8 6.6l1.65-1.65', strokeWidth: 1.15, strokeLinecap: 'square', strokeLinejoin: 'miter' }
    ]
  },
  {
    id: 'vault-crate',
    name: 'Archive Crate',
    category: 'Structure & Archive',
    form: 'squared',
    keywords: 'archive storage cold vault box releases backup',
    shapes: [
      { tag: 'rect', x: 1.6, y: 2.75, width: 12.8, height: 2.75, rx: 0.35, strokeWidth: 1.2 },
      { tag: 'rect', x: 2.6, y: 5.5, width: 10.8, height: 7.75, rx: 0.35, strokeWidth: 1.2 },
      { tag: 'rect', x: 6.05, y: 7.85, width: 3.9, height: 1.35, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 4.25, cy: 11.45, r: 0.55, fill: 'currentColor', stroke: 'none' },
      { tag: 'circle', cx: 11.75, cy: 11.45, r: 0.55, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'ribbon-mark',
    name: 'Bookmark Flag',
    category: 'Structure & Archive',
    form: 'squared',
    keywords: 'saved views bookmark flag important keep',
    shapes: [
      { tag: 'path', d: 'M3.75 2h8.5v12.15L8 11.15L3.75 14.15Z', strokeWidth: 1.2, strokeLinejoin: 'miter' },
      { tag: 'path', d: 'M3.75 4.75h8.5', strokeWidth: 1.1 },
      { tag: 'circle', cx: 8, cy: 7.5, r: 0.9, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'compass-rose',
    name: 'Compass',
    category: 'Structure & Archive',
    form: 'rounded',
    keywords: 'explore misc navigation discovery map travel',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8, r: 6, strokeWidth: 1.25 },
      { tag: 'path', d: 'M8 2v1.15M8 12.85V14M2 8h1.15M12.85 8H14', strokeWidth: 1.1, strokeLinecap: 'round' },
      { tag: 'path', d: 'M10.85 5.15L8.9 8.9L7.1 7.1Z', fill: 'currentColor', stroke: 'none' },
      { tag: 'path', d: 'M5.15 10.85L7.1 7.1L8.9 8.9Z', strokeWidth: 1.1, strokeLinejoin: 'round' }
    ]
  },
  {
    id: 'pin-anchor',
    name: 'Anchor Pin',
    category: 'Structure & Archive',
    form: 'rounded',
    keywords: 'location places pin map travel bookmark',
    shapes: [
      { tag: 'path', d: 'M8 14.15S3.35 10.15 3.35 6.6a4.65 4.65 0 1 1 9.3 0c0 3.55-4.65 7.55-4.65 7.55Z', strokeWidth: 1.25, strokeLinejoin: 'round' },
      { tag: 'circle', cx: 8, cy: 6.6, r: 1.75, strokeWidth: 1.15 },
      { tag: 'circle', cx: 8, cy: 6.6, r: 0.55, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'clock-cycle',
    name: 'Cycle Timer',
    category: 'Structure & Archive',
    form: 'rounded',
    keywords: 'recent schedule history sprint calendar time',
    shapes: [
      { tag: 'circle', cx: 8, cy: 8, r: 6, strokeWidth: 1.25 },
      { tag: 'path', d: 'M8 2v1M14 8h-1M8 14v-1M2 8h1', strokeWidth: 1.1, strokeLinecap: 'round' },
      { tag: 'path', d: 'M8 8V4.65M8 8l2.55 1.55', strokeWidth: 1.25, strokeLinecap: 'round' },
      { tag: 'circle', cx: 8, cy: 8, r: 0.9, fill: 'currentColor', stroke: 'none' }
    ]
  },
  {
    id: 'crest-star',
    name: 'North Star',
    category: 'Structure & Archive',
    form: 'rounded',
    keywords: 'favorites featured highlights best curated special',
    shapes: [
      {
        tag: 'path',
        d: 'M8 1.65C8.45 5.45 10.55 7.55 14.35 8c-3.8.45-5.9 2.55-6.35 6.35C7.55 10.55 5.45 8.45 1.65 8 5.45 7.55 7.55 5.45 8 1.65Z',
        strokeWidth: 1.2,
        strokeLinejoin: 'round'
      },
      { tag: 'circle', cx: 8, cy: 8, r: 1.1, fill: 'currentColor', stroke: 'none' }
    ]
  }
];

export const DEFAULT_RECENT_SYMBOLS: readonly string[] = [
  'matrix-pads',
  'rotary-dial',
  'film-frame',
  'bookshelf',
  'code-tile'
];

const SELECTABLE_MAP = new Map<string, SymbolDef>(SYMBOLS.map((s) => [s.id, s]));
const ALL_SYMBOL_MAP = new Map<string, SymbolDef>([
  [DEFAULT_CHANNEL_SYMBOL.id, DEFAULT_CHANNEL_SYMBOL],
  [DEFAULT_CATEGORY_SYMBOL.id, DEFAULT_CATEGORY_SYMBOL],
  ...SYMBOLS.map((s) => [s.id, s] as const)
]);
const ROW_TINT_SET = new Set<string>(ROW_TINT_IDS);
const ROW_TINT_LABELS = new Map<RowTintId, string>(
  ROW_TINTS.filter((t): t is { id: RowTintId; label: string } => t.id !== null).map((t) => [t.id, t.label])
);

export function isSelectableSymbolId(raw?: string | null): boolean {
  if (typeof raw !== 'string') return false;
  return SELECTABLE_MAP.has(raw.trim());
}

export function normalizeSymbolId(raw?: string | null): string {
  if (typeof raw !== 'string') return '';
  const trimmed = raw.trim();
  if (!trimmed || trimmed === '#') return '';
  return SELECTABLE_MAP.has(trimmed) ? trimmed : '';
}

export function isRowTintId(raw?: string | null): raw is RowTintId {
  if (typeof raw !== 'string') return false;
  return ROW_TINT_SET.has(raw.trim());
}

export function normalizeRowTint(raw?: string | null): RowTintId | null {
  if (typeof raw !== 'string') return null;
  const trimmed = raw.trim();
  return ROW_TINT_SET.has(trimmed) ? (trimmed as RowTintId) : null;
}

export function tintLabel(raw?: string | null): string {
  const id = normalizeRowTint(raw);
  return id ? (ROW_TINT_LABELS.get(id) ?? 'Monochrome') : 'Monochrome';
}

export function hasCustomSymbol(icon?: string | null): boolean {
  return normalizeSymbolId(icon) !== '';
}

export function defaultChannelSymbolId(channel?: { kind?: string; slug?: string } | null): string {
  if (channel?.kind === 'scratchpad' || channel?.slug === '_') return SCRATCHPAD_SYMBOL_ID;
  return DEFAULT_CHANNEL_SYMBOL_ID;
}

export function resolveChannelSymbolId(channel?: { icon?: string | null; kind?: string; slug?: string } | null): string {
  const custom = normalizeSymbolId(channel?.icon);
  return custom || defaultChannelSymbolId(channel);
}

export function resolveCategorySymbolId(category?: { icon?: string | null } | null): string {
  const custom = normalizeSymbolId(category?.icon);
  return custom || DEFAULT_CATEGORY_SYMBOL_ID;
}

export function getSymbol(id?: string | null, fallback: 'channel' | 'category' = 'channel'): SymbolDef {
  if (typeof id === 'string') {
    const found = ALL_SYMBOL_MAP.get(id.trim());
    if (found) return found;
  }
  return fallback === 'category' ? DEFAULT_CATEGORY_SYMBOL : DEFAULT_CHANNEL_SYMBOL;
}

export function filterSymbols(query: string): SymbolDef[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...SYMBOLS];
  return SYMBOLS.filter(
    (s) =>
      s.name.toLowerCase().includes(q) ||
      s.id.toLowerCase().includes(q) ||
      s.category.toLowerCase().includes(q) ||
      s.keywords.toLowerCase().includes(q)
  );
}

export const RECENT_SYMBOLS_LIMIT = 5;

export function recentSymbolsStorageKey(libraryId: string | null): string {
  return `wzyrm_recent_symbols_v1:${libraryId ?? 'local'}`;
}

export function parseRecentSymbols(raw: string | null): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  const push = (id: unknown) => {
    if (typeof id !== 'string') return;
    const norm = normalizeSymbolId(id);
    if (!norm || seen.has(norm)) return;
    seen.add(norm);
    out.push(norm);
  };
  if (raw) {
    try {
      const parsed = JSON.parse(raw);
      if (Array.isArray(parsed)) {
        for (const item of parsed) {
          push(item);
          if (out.length >= RECENT_SYMBOLS_LIMIT) return out;
        }
      }
    } catch {}
  }
  for (const fallback of DEFAULT_RECENT_SYMBOLS) {
    push(fallback);
    if (out.length >= RECENT_SYMBOLS_LIMIT) break;
  }
  return out;
}

export function bumpRecentSymbol(current: readonly string[], symbolId: string): string[] {
  const norm = normalizeSymbolId(symbolId);
  if (!norm) return parseRecentSymbols(JSON.stringify(current));
  return parseRecentSymbols(JSON.stringify([norm, ...current.filter((id) => id !== norm)]));
}

export function loadRecentSymbols(libraryId: string | null): string[] {
  try {
    return parseRecentSymbols(localStorage.getItem(recentSymbolsStorageKey(libraryId)));
  } catch {
    return [...DEFAULT_RECENT_SYMBOLS];
  }
}

export function recordRecentSymbol(libraryId: string | null, symbolId: string): string[] {
  const next = bumpRecentSymbol(loadRecentSymbols(libraryId), symbolId);
  try {
    localStorage.setItem(recentSymbolsStorageKey(libraryId), JSON.stringify(next));
  } catch {}
  return next;
}
