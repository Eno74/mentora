import type { ReactNode } from 'react';
import type { TranscriptParagraph } from './model.ts';
import { clock, kindText } from './transcript.ts';

/**
 * A paragraph to show: `id` is unique in the list, `where` names its transcript or links the page it was said at,
 * `week` is the week of its class (0 or none when not known).
 */
export interface ShownRemark extends TranscriptParagraph {
  id: string;
  where?: ReactNode;
  week?: number;
}

/** The professor's words, paragraph by paragraph: what each one is, when it was said, and where. */
export function RemarkList({ remarks }: { remarks: readonly ShownRemark[] }) {
  return (
    <ul className="list">
      {remarks.map((r) => (
        // A remark's text can be selected and asked about in the AI chat (see LecturePage).
        <li key={r.id} className="remark" data-ask-source="transcript" data-ask-page={r.page}>
          <span className="remark-head">
            {r.week ? <span className="badge">{r.week}주차</span> : null}
            <span className={`badge badge-${r.kind}`}>{kindText(r.kind)}</span>
            {r.decided === 'pending' && <span className="muted">추정</span>}
            {r.start >= 0 && <span className="muted">{clock(r.start)}</span>}
            {r.where && <span className="muted">{r.where}</span>}
          </span>
          <span className="remark-text">{r.text}</span>
        </li>
      ))}
    </ul>
  );
}
