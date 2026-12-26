/** What the dialogs of a merge and of its undo share: the body, with its styles. */
import type { HTMLAttributes } from 'preact';
import './merge-members.css';

export const MergeBody = (props: HTMLAttributes<HTMLDivElement>) => <div {...props} class="merge-body" />;
