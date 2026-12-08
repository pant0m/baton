"use client";

import { decode, extensions } from "@baton/editor";
import type { Agent, Member } from "@baton/core";
import { Editor } from "@tiptap/core";
import { createPortal } from "react-dom";
import { Suspense, lazy, useEffect, useRef, useState, type ReactNode } from "react";
import { useApi } from "../platform/api-context";
import { HtmlSandboxBlock } from "../shared/html-sandbox-block";
import { Markdown } from "../shared/markdown";
import { escapeMentionLabel } from "../shared/unified-composer-popover";

const LazyMermaidDiagram = lazy(() =>
  import("../shared/mermaid-diagram").then(({ MermaidDiagram }) => ({ default: MermaidDiagram })),
);

export function DocReadonlyContent({
  content,
  slug,
  members,
  agents,
}: {
  content: string;
  slug: string;
  members: readonly Member[];
  agents: readonly Agent[];
}) {
  const api = useApi();
  const host = useRef<HTMLDivElement>(null);
  const editorRef = useRef<Editor | undefined>(undefined);
  const latest = useRef({ slug, members, agents });
  latest.current = { slug, members, agents };
  const [portals, setPortals] = useState<Map<HTMLElement, ReactNode>>(new Map());

  useEffect(() => {
    const element = host.current;
    if (!element) return;
    const portal = (target: HTMLElement, child?: ReactNode) =>
      setPortals((previous) => {
        const next = new Map(previous);
        if (child == null) next.delete(target);
        else next.set(target, child);
        return next;
      });

    const ed = new Editor({
      element,
      extensions,
      content: "",
      editable: false,
      injectCSS: false,
      editorProps: {
        attributes: {
          class: "outline-none",
        },
      },
    });
    editorRef.current = ed;

    ed.view.setProps({
      markViews: {
        link: (mark) => {
          const a = document.createElement("a");
          const href = String(mark.attrs.href);
          if (/^\/api\/attachments\/[0-9a-f-]+(?:\?download=1)?$/i.test(href)) {
            a.href = (api.baseUrl ?? "") + href.split("?")[0] + "?download=1";
            a.dataset.attachmentLink = "true";
            a.className =
              "inline-flex items-center gap-1 rounded-control border border-divider bg-surface-subtle px-1.5 py-0.5 text-caption no-underline hover:underline";
          } else if (/^(https?:|mailto:|\/[^/]|#)/i.test(href)) {
            a.href = href;
          }
          a.target = "_blank";
          a.rel = "noopener noreferrer";
          return { dom: a, contentDOM: a };
        },
      },
      nodeViews: {
        ...ed.view.props.nodeViews,
        mention: (node) => {
          const el = document.createElement("span");
          portal(
            el,
            <Markdown
              source={`[${escapeMentionLabel(node.attrs.label)}](${node.attrs.href})`}
              slug={latest.current.slug}
              members={latest.current.members}
              agents={latest.current.agents}
            />,
          );
          return { dom: el, destroy: () => portal(el) };
        },
        image: (node) => {
          const src = String(node.attrs.src);
          if (/^\/api\/attachments\/[0-9a-f-]+$/i.test(src)) {
            const el = document.createElement("img");
            el.src = (api.baseUrl ?? "") + src;
            el.alt = node.attrs.alt ?? "";
            el.loading = "lazy";
            return { dom: el };
          }
          const el = document.createElement("a");
          el.textContent = node.attrs.alt || src;
          if (/^https?:/i.test(src)) el.href = src;
          el.target = "_blank";
          el.rel = "noopener noreferrer";
          return { dom: el };
        },
        codeBlock: (node) => {
          const dom = document.createElement("div");
          const pre = document.createElement("pre");
          const code = document.createElement("code");
          const preview = document.createElement("div");
          pre.append(code);
          dom.append(pre, preview);
          preview.contentEditable = "false";
          const paint = (n: typeof node) => {
            if (n.attrs.language === "mermaid") {
              pre.hidden = true;
              portal(
                preview,
                <Suspense fallback={<pre className="overflow-x-auto bg-canvas p-3 font-mono text-caption text-ink"><code>{n.textContent}</code></pre>}>
                  <LazyMermaidDiagram source={n.textContent} />
                </Suspense>,
              );
            } else if (["html", "htm"].includes(n.attrs.language)) {
              pre.hidden = true;
              portal(preview, <HtmlSandboxBlock source={n.textContent} />);
            } else {
              pre.hidden = false;
              if (preview.childNodes.length) portal(preview);
            }
          };
          paint(node);
          return {
            dom,
            contentDOM: code,
            update: (n) => {
              if (n.type !== node.type) return false;
              paint(n);
              return true;
            },
            ignoreMutation: (m) => preview.contains(m.target),
            destroy: () => portal(preview),
          };
        },
      },
    });

    ed.commands.setContent(decode(content, ed.schema), { emitUpdate: false });

    return () => {
      ed.destroy();
      editorRef.current = undefined;
    };
  }, [api]);

  useEffect(() => {
    const ed = editorRef.current;
    if (!ed || ed.isDestroyed) return;
    ed.commands.setContent(decode(content, ed.schema), { emitUpdate: false });
  }, [content]);

  return (
    <div className="min-w-0">
      <div
        ref={host}
        className="wrap-anywhere [&_.ProseMirror>*]:py-1 [&_h1]:text-title [&_h2]:text-heading [&_h1]:font-semibold [&_h2]:font-semibold [&_h3]:font-semibold [&_ul]:list-disc [&_ol]:list-decimal [&_li]:ml-5 [&_blockquote]:border-l-2 [&_blockquote]:border-border-strong [&_blockquote]:pl-3 [&_blockquote]:text-muted [&_pre]:overflow-auto [&_pre]:rounded-control [&_pre]:bg-surface-subtle [&_pre]:p-3 [&_pre]:font-mono [&_pre]:text-caption [&_code]:font-mono [&_table]:my-2 [&_td]:border [&_td]:border-divider [&_td]:p-2 [&_th]:border [&_th]:border-divider [&_th]:bg-surface-subtle/50 [&_th]:p-2 [&_img]:max-h-96 [&_a]:text-action [&_mark]:rounded-[0.1875rem] [&_mark]:bg-warning-surface [&_mark]:px-0.5 [&_mark]:text-inherit [&_[data-mention-kind]]:inline-flex [&_span[contenteditable=false]_div]:inline [&_span[contenteditable=false]_p]:inline"
      />
      {Array.from(portals, ([el, child]) => createPortal(child, el))}
    </div>
  );
}
