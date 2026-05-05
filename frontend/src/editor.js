import { EditorState, Compartment } from '@codemirror/state';
import {
  EditorView, keymap, placeholder,
  highlightActiveLine, drawSelection, rectangularSelection,
} from '@codemirror/view';
import { history, historyKeymap, defaultKeymap, insertNewlineAndIndent } from '@codemirror/commands';
import { closeBrackets, closeBracketsKeymap, autocompletion, completionKeymap } from '@codemirror/autocomplete';
import { oneDark } from '@codemirror/theme-one-dark';
import { PromQLExtension } from '@prometheus-io/codemirror-promql';

// ── Theme overlay to match the app's design ───────────────────────────────────
const appTheme = EditorView.theme({
  '&': {
    fontSize: '14px',
    fontFamily: "'JetBrains Mono', 'Fira Code', Consolas, 'Courier New', monospace",
    backgroundColor: '#0d1117',
    height: '100%',
  },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': {
    overflow: 'auto',
    fontFamily: 'inherit',
  },
  '.cm-content': {
    padding: '12px 16px',
    minHeight: '80px',
    caretColor: '#58a6ff',
  },
  '.cm-line': { lineHeight: '1.6' },
  '.cm-cursor': { borderLeftColor: '#58a6ff' },
  '.cm-selectionBackground': { backgroundColor: 'rgba(88,166,255,0.2) !important' },
  // Autocomplete dropdown
  '.cm-tooltip.cm-tooltip-autocomplete': {
    fontFamily: 'inherit',
    fontSize: '13px',
    border: '1px solid #30363d',
    backgroundColor: '#161b22',
    borderRadius: '6px',
    boxShadow: '0 8px 24px rgba(0,0,0,0.4)',
  },
  '.cm-tooltip.cm-tooltip-autocomplete ul': {
    maxHeight: '260px',
  },
  '.cm-tooltip.cm-tooltip-autocomplete ul li': {
    padding: '4px 12px',
    lineHeight: '1.5',
  },
  '.cm-tooltip.cm-tooltip-autocomplete ul li[aria-selected]': {
    backgroundColor: 'rgba(88,166,255,0.15)',
    color: '#e6edf3',
  },
  '.cm-completionLabel': { color: '#e6edf3' },
  '.cm-completionDetail': { color: '#8b949e', marginLeft: '8px', fontStyle: 'italic' },
  '.cm-completionIcon': { paddingRight: '6px' },
  // Completion type colors
  '.cm-completionIcon-function:after': { content: '"ƒ"', color: '#bc8cff' },
  '.cm-completionIcon-keyword:after': { content: '"k"', color: '#ff7b72' },
  '.cm-completionIcon-variable:after': { content: '"m"', color: '#ffa657' },
  '.cm-completionIcon-constant:after': { content: '"c"', color: '#3fb950' },
  // Placeholder
  '.cm-placeholder': { color: '#484f58' },
}, { dark: true });

// ── Module state ──────────────────────────────────────────────────────────────
let _view = null;

// ── Public API ────────────────────────────────────────────────────────────────

/**
 * createEditor(container, { onRun, onSubmit })
 * Mounts a CodeMirror 6 PromQL editor into `container`.
 * The PromQL extension calls the local Prometheus-compatible API for completions.
 */
export function createEditor(container, { onRun, onSubmit }) {
  const promql = new PromQLExtension();
  promql.activateCompletion(true);
  promql.setComplete({
    remote: {
      url: window.location.origin,
      errorHandler: (err) => console.warn('PromQL completion error:', err),
    },
  });

  // Keyboard shortcuts — run on Ctrl/Cmd+Enter, submit on Shift+Enter
  const customKeys = [
    {
      key: 'Ctrl-Enter', mac: 'Cmd-Enter',
      run: () => { onRun(); return true; },
    },
    {
      key: 'Shift-Enter',
      run: () => { onSubmit(); return true; },
    },
    // Let Enter insert a newline (don't hijack it)
    { key: 'Enter', run: insertNewlineAndIndent },
  ];

  const state = EditorState.create({
    doc: '',
    extensions: [
      oneDark,
      appTheme,
      history(),
      drawSelection(),
      rectangularSelection(),
      highlightActiveLine(),
      closeBrackets(),
      autocompletion(),
      keymap.of([
        ...customKeys,
        ...closeBracketsKeymap,
        ...completionKeymap,
        ...historyKeymap,
        ...defaultKeymap,
      ]),
      placeholder('Type your PromQL query here…'),
      EditorView.lineWrapping,
      promql.asExtension(),
    ],
  });

  _view = new EditorView({ state, parent: container });
  return _view;
}

/** Returns the current editor content (trimmed). */
export function getValue() {
  return _view ? _view.state.doc.toString() : '';
}

/** Replaces the entire editor content. */
export function setValue(text) {
  if (!_view) return;
  _view.dispatch({
    changes: { from: 0, to: _view.state.doc.length, insert: text ?? '' },
  });
}

/** Focuses the editor. */
export function focus() {
  _view?.focus();
}
