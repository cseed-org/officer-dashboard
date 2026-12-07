/**
 * Read-only rendering: Markdown → document → Preact elements. No HTML string is ever built or
 * injected; text is text, and a link keeps only an http(s) or mailto target.
 */
import type { ComponentChildren, JSX } from 'preact';
import type { Mark, Node } from 'prosemirror-model';
import { parseMarkdown, safeHref } from './markdown';

function wrapMark(mark: Mark, child: ComponentChildren, key: number): JSX.Element {
  switch (mark.type.name) {
    case 'strong':
      return <strong key={key}>{child}</strong>;
    case 'em':
      return <em key={key}>{child}</em>;
    case 'code':
      return <code key={key}>{child}</code>;
    case 'link': {
      const href = safeHref(mark.attrs.href as string);
      return href ? (
        <a key={key} href={href} title={(mark.attrs.title as string | null) ?? undefined} target="_blank" rel="noopener noreferrer">
          {child}
        </a>
      ) : (
        <span key={key}>{child}</span>
      );
    }
    default:
      return <span key={key}>{child}</span>;
  }
}

function inline(node: Node, i: number): ComponentChildren {
  if (node.type.name === 'hard_break') return <br key={i} />;
  let out: ComponentChildren = node.text ?? '';
  // Innermost mark first, so <a><strong>x</strong></a> nests as written.
  for (let m = node.marks.length - 1; m >= 0; m--) out = wrapMark(node.marks[m]!, out, i);
  return node.marks.length ? out : <>{out}</>;
}

function children(node: Node): ComponentChildren[] {
  const out: ComponentChildren[] = [];
  node.forEach((child, _o, i) => out.push(child.isInline ? inline(child, i) : block(child, i)));
  return out;
}

function block(node: Node, key: number): JSX.Element {
  switch (node.type.name) {
    case 'heading': {
      const H = `h${node.attrs.level}` as 'h1' | 'h2' | 'h3';
      return <H key={key}>{children(node)}</H>;
    }
    case 'blockquote':
      return <blockquote key={key}>{children(node)}</blockquote>;
    case 'horizontal_rule':
      return <hr key={key} />;
    case 'code_block':
      return (
        <pre key={key}>
          <code>{node.textContent}</code>
        </pre>
      );
    case 'bullet_list':
      return <ul key={key}>{children(node)}</ul>;
    case 'ordered_list':
      return (
        <ol key={key} start={node.attrs.order === 1 ? undefined : node.attrs.order}>
          {children(node)}
        </ol>
      );
    case 'list_item':
      return node.attrs.checked === null ? (
        <li key={key}>{children(node)}</li>
      ) : (
        <li key={key} class="rt-task" data-checked={String(node.attrs.checked)}>
          <input type="checkbox" class="rt-check" checked={node.attrs.checked} disabled aria-label={node.attrs.checked ? 'Done' : 'Not done'} />
          <div>{children(node)}</div>
        </li>
      );
    default:
      return <p key={key}>{children(node)}</p>;
  }
}

/** The rendered blocks of a Markdown string. */
export function renderMarkdown(md: string): ComponentChildren {
  return children(parseMarkdown(md));
}
