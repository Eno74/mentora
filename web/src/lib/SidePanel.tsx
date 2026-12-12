import { type ReactNode, useRef } from 'react';
import { CloseButton, useDismiss } from './popup.tsx';
import { Glyph, type GlyphName } from './shell.tsx';

export type PanelTab = 'summary' | 'tutor' | 'transcripts';

export interface PanelTabInfo {
  id: PanelTab;
  label: string;
  glyph: GlyphName;
}

/**
 * The lecture's panel at the right edge, or a sheet over the lecture on a narrow screen: a row of icon tabs (the one
 * open also shows its name) and the open tab under it. As a sheet it is a popup: a press outside it or Esc closes it,
 * asking first when `dirty` (a question typed and not sent).
 */
export function SidePanel({
  tabs,
  tab,
  onTab,
  sheet,
  dirty,
  onClose,
  children,
}: {
  tabs: PanelTabInfo[];
  tab: PanelTab;
  onTab: (tab: PanelTab) => void;
  sheet: boolean;
  dirty: boolean;
  onClose: () => void;
  /** Every tab's content, each a tabpanel hidden unless open (so the conversation keeps its state). */
  children: ReactNode;
}) {
  const panel = useRef<HTMLElement>(null);
  useDismiss(panel, sheet, onClose, dirty);
  return (
    <aside
      ref={panel}
      id="chat-panel"
      className={sheet ? 'chat-panel chat-sheet' : 'chat-panel'}
      aria-label="강의 패널"
    >
      <header className="panel-head">
        <div className="panel-tabs" role="tablist" aria-label="패널">
          {tabs.map((t) => (
            <button
              key={t.id}
              type="button"
              role="tab"
              id={`panel-tab-${t.id}`}
              aria-controls={`panel-${t.id}`}
              aria-selected={t.id === tab}
              title={t.label}
              onClick={() => onTab(t.id)}
            >
              <Glyph name={t.glyph} />
              <span className={t.id === tab ? 'panel-tab-label' : 'visually-hidden'}>{t.label}</span>
            </button>
          ))}
        </div>
        {sheet ? (
          <CloseButton onClick={onClose} />
        ) : (
          <button type="button" className="icon-button" aria-label="패널 접기" title="패널 접기" onClick={onClose}>
            <Glyph name="panelRight" />
          </button>
        )}
      </header>
      {children}
    </aside>
  );
}

/** One tab's content in the panel. */
export function PanelBody({ id, open, children }: { id: PanelTab; open: boolean; children: ReactNode }) {
  return (
    <section
      className="panel-body"
      role="tabpanel"
      id={`panel-${id}`}
      aria-labelledby={`panel-tab-${id}`}
      hidden={!open}
    >
      {children}
    </section>
  );
}
