// What static/luaeditor.js takes from CodeMirror; build.sh makes ../web/static/vendor/codemirror.js of it.
import { EditorState, Compartment } from "@codemirror/state";
import { EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, highlightSpecialChars, drawSelection, hoverTooltip } from "@codemirror/view";
import { history, historyKeymap, defaultKeymap, indentMore, indentLess } from "@codemirror/commands";
import { search, searchKeymap, highlightSelectionMatches } from "@codemirror/search";
import { autocompletion, completionKeymap, completionStatus, closeBrackets, closeBracketsKeymap, startCompletion } from "@codemirror/autocomplete";
import { setDiagnostics, lintGutter, lintKeymap } from "@codemirror/lint";
import { StreamLanguage, syntaxHighlighting, bracketMatching, indentOnInput, indentUnit } from "@codemirror/language";
import { classHighlighter } from "@lezer/highlight";
import { lua } from "@codemirror/legacy-modes/mode/lua";
import { json } from "@codemirror/lang-json";
import { unifiedMergeView } from "@codemirror/merge";

globalThis.CodeMirror = {
  EditorState, Compartment, EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, highlightSpecialChars,
  drawSelection, hoverTooltip, history, historyKeymap, defaultKeymap, indentMore, indentLess, search, searchKeymap,
  highlightSelectionMatches, autocompletion, completionKeymap, completionStatus, closeBrackets, closeBracketsKeymap, startCompletion,
  setDiagnostics, lintGutter, lintKeymap, syntaxHighlighting, bracketMatching, indentOnInput, indentUnit,
  classHighlighter, json, unifiedMergeView, lua: () => StreamLanguage.define(lua),
};
