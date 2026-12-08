import {
  workKeys, type IssueDetail, type Project, attachmentPreviewKind, createDocHeadingSlugger, useDocReference, paths, type Agent, type Member,
  type ProjectListItem, type Squad, type Workflow,
} from "@baton/core";
import { CheckIcon, CopyIcon, EyeIcon, Icon, IconButton, useCopy } from "@baton/ui";
import ReactMarkdown, { type Components } from "react-markdown";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import remarkCjkFriendly from "remark-cjk-friendly/parseOnly";
import remarkGfm from "remark-gfm";
import { lazy, Suspense, createContext, useContext, useImperativeHandle, useRef, useState, type ReactNode, type RefObject } from "react";
import { t } from "../i18n";
import { useQuery } from "@tanstack/react-query";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi, useOptionalApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { indexBy } from "./actor-directory";
import { AttachmentPreviewDialog, type PreviewFile } from "./attachment-preview-dialog";
import { HtmlSandboxBlock } from "./html-sandbox-block";
import { ImageThumbnail } from "./image-thumbnail";
import { IssueHoverCard } from "./issue-hover-card";
import { MarkdownTable } from "./markdown-table";
import { plainText, type MarkdownElement } from "./markdown-text";

const LazyMermaidDiagram = lazy(() =>
  import("./mermaid-diagram").then(({ MermaidDiagram }) => ({ default: MermaidDiagram })),
);

// Mention links may carry upper-case ids, so lookups compare ids case-insensitively.
const lowerCaseId = (item: { id: string }) => item.id.toLowerCase();
const lowerCaseUserId = (member: Member) => member.userId.toLowerCase();

const uuid = "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}";
const mention = new RegExp(`^mention://(member|issue|agent|squad|project|workflow|doc)/(${uuid})$`);
const allMention = "mention://all/all";
const issueShorthand = /^issue-ref:\/\/([A-Z][A-Z0-9]{1,9}-\d+)$/;
const inlineIssueToken = /(^|[\s([>])#([A-Z][A-Z0-9]{1,9}-\d+)\b/g;
const attachment = new RegExp(`^(/api/attachments/${uuid})(?:\\?download=1)?$`);
const external = /^(?:https?|mailto):/i;

const schema = {
  ...defaultSchema,
  protocols: { ...defaultSchema.protocols, href: ["http", "https", "mailto", "mention", "issue-ref"], src: ["http", "https", "mailto"] },
};

function ExternalLink({ href, children, download }: { href?: string; children: ReactNode; download?: boolean }) {
  return href && (download || external.test(href))
    ? <a href={href} rel="noopener noreferrer" target="_blank">{children}</a>
    : <>{children}</>;
}

// A thumbnail inside a link stays a plain image, so the page never nests a button in a link.
const InsideLink = createContext(false);

function MarkdownImageThumbnail({ src, alt, onOpen }: { src: string; alt: string; onOpen: () => void }) {
  if (useContext(InsideLink)) return <img src={src} alt={alt} loading="lazy" className="max-h-48 max-w-full rounded-control border border-divider object-contain" />;
  return <ImageThumbnail src={src} alt={alt} onOpen={onOpen} />;
}

/**
 * Holds the open preview outside the Markdown render. Markdown's element renderers are recreated on every render, so
 * re-rendering it would replace the button that opened the preview and focus could not return to it.
 */
function PreviewHost({ apiBase, openRef }: { apiBase: string; openRef: RefObject<((file: PreviewFile) => void) | null> }) {
  const [previewing, setPreviewing] = useState<PreviewFile>();
  useImperativeHandle(openRef, () => setPreviewing, []);
  return previewing ? <AttachmentPreviewDialog file={previewing} apiBase={apiBase} onClose={() => setPreviewing(undefined)} /> : null;
}

function containsImage(node: MarkdownElement["children"][number]): boolean {
  return node.type === "element" && (node.tagName === "img" || node.children.some(containsImage));
}

function restrictMentionLinks(parent: { children: MarkdownElement["children"] }, source: string) {
  parent.children = parent.children.map(child => {
    if (child.type !== "element") return child;
    const href = child.properties.href;
    if (child.tagName === "a" && typeof href === "string" && /^issue-ref:/i.test(href) && child.position !== undefined) {
      return { type: "element", tagName: "span", properties: {}, children: [{ type: "text", value: plainText(child) }] };
    }
    if (child.tagName === "a" && typeof href === "string" && /^mention:/i.test(href)) {
      const start = child.position?.start.offset;
      const end = child.position?.end.offset;
      const raw = start === undefined || end === undefined ? "" : source.slice(start, end);
      const validMention = href === allMention || mention.test(href);
      const suffix = `](${href})`;
      const label = raw.slice(1, -suffix.length);
      // A delimiter is unescaped after an even number of backslashes, including zero.
      const invalidLabel = /(?<!\\)(?:\\\\)*(?:\]|!\[)/.test(label) || child.children.some(containsImage);
      // The parsed URL alone loses the distinction between inline links and other Markdown forms.
      if (!validMention || !raw.startsWith("[") ||
          !raw.endsWith(suffix) || /[\r\n]/.test(raw) || invalidLabel) {
        return { type: "element", tagName: "span", properties: {}, children: [{ type: "text", value: plainText(child) }] };
      }
    }
    restrictMentionLinks(child, source);
    return child;
  });
}

type MarkdownNode = {
  type: string;
  value?: string;
  url?: string;
  position?: { start: { offset?: number }; end: { offset?: number } };
  children?: MarkdownNode[];
};

function linkInlineIssueRefs(node: MarkdownNode) {
  if (!node.children || node.type === "link" || node.type === "linkReference" || node.type === "code" || node.type === "inlineCode") {
    return;
  }
  const next: MarkdownNode[] = [];
  for (const child of node.children) {
    if (child.type === "text" && typeof child.value === "string" && child.value.includes("#")) {
      inlineIssueToken.lastIndex = 0;
      let cursor = 0;
      let matched = false;
      for (let match = inlineIssueToken.exec(child.value); match !== null; match = inlineIssueToken.exec(child.value)) {
        matched = true;
        const prefix = match[1] ?? "";
        const ident = match[2] ?? "";
        const tokenStart = match.index + prefix.length;
        if (tokenStart > cursor) {
          next.push({ type: "text", value: child.value.slice(cursor, tokenStart) });
        }
        next.push({
          type: "link",
          url: `issue-ref://${ident}`,
          children: [{ type: "text", value: `#${ident}` }],
        });
        cursor = tokenStart + 1 + ident.length;
      }
      if (matched) {
        if (cursor < child.value.length) {
          next.push({ type: "text", value: child.value.slice(cursor) });
        }
        continue;
      }
    }
    linkInlineIssueRefs(child);
    next.push(child);
  }
  node.children = next;
}

function literalFootnotes(node: MarkdownNode, source: string) {
  if (!node.children) return;
  node.children = node.children.map(child => {
    if (child.type === "footnoteReference" || child.type === "footnoteDefinition") {
      const start = child.position?.start.offset;
      const end = child.position?.end.offset;
      if (start === undefined || end === undefined) return child;
      const text = { type: "text", value: source.slice(start, end) };
      return child.type === "footnoteReference" ? text : { type: "paragraph", children: [text] };
    }
    literalFootnotes(child, source);
    return child;
  });
}

const SmallHeading = ({ children }: { children?: ReactNode }) => <h6 className="font-semibold">{children}</h6>;

function codeBlockLanguage(node: MarkdownElement | undefined): string | undefined {
  const codeNode = node?.children.find(
    (child): child is Extract<MarkdownElement["children"][number], { type: "element" }> =>
      child.type === "element" && child.tagName === "code",
  );
  const rawClass = codeNode?.properties.className;
  if (!Array.isArray(rawClass)) return undefined;
  for (const item of rawClass) {
    if (typeof item === "string" && item.startsWith("language-")) {
      return item.slice("language-".length).toLowerCase();
    }
  }
  return undefined;
}

function CodeBlock({ children, raw }: { children?: ReactNode; raw: string }) {
  // A failed write keeps the copy label; the code stays selectable by hand.
  const { status, copy } = useCopy(1_500);
  const copied = status === "copied";

  return (
    <div className="group relative my-2">
      <pre className="overflow-x-auto rounded-control border border-divider bg-canvas p-3 pr-16 font-mono text-caption">{children}</pre>
      {raw.trim().length > 0 && (
        <button
          type="button"
          onClick={() => void copy(raw)}
          className="absolute top-2 right-2 inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface/90 px-2 py-1 text-dense font-medium text-muted opacity-0 shadow-(--shadow-card) transition-opacity group-hover:opacity-100 hover:text-ink focus-visible:opacity-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
          aria-label={t(copied ? "copied" : "chatCopyCode")}
        >
          {copied ? <CheckIcon /> : <CopyIcon />}
          <span>{t(copied ? "copied" : "chatCopyCode")}</span>
        </button>
      )}
    </div>
  );
}

function DocumentChip({ id, slug }: { id: string; slug: string }) {
  const workspace = useWorkspace();
  const reference = useDocReference(useApi(), workspace.id, id);
  const icon = (
    <Icon className="size-3.5 shrink-0 opacity-75">
      <path d="M7 3.5h6.5L18 8v12.5H7z" />
      <path d="M13.5 3.5V8H18" />
    </Icon>
  );
  if (reference.data?.status !== "visible") {
    const label = reference.data?.status === "deleted" ? "docRefDeleted" : reference.isPending ? "mentionDoc" : "docRefHidden";
    return (
      <span className="inline-flex max-w-[min(18rem,100%)] items-center gap-1 rounded-control bg-surface px-1.5 align-middle text-muted" data-mention-kind="doc">
        {icon}
        <span className="truncate">{t(label)}</span>
      </span>
    );
  }
  return (
    <NavigationLink
      href={paths.doc(slug, id)}
      data-mention-kind="doc"
      className="inline-flex max-w-[min(18rem,100%)] items-center gap-1 rounded-control bg-info-surface px-1.5 align-middle no-underline!"
    >
      {icon}
      <span className="truncate">{reference.data.title}</span>
    </NavigationLink>
  );
}

type ReferenceKind = "issue" | "project" | "workflow";

function ReferenceAccess({ kind, id, children }: { kind: ReferenceKind; id: string; children: ReactNode }) {
  const api = useOptionalApi();
  const workspaceId = api?.getWorkspaceId() ?? "";
  const reference = useQuery<IssueDetail | Project | Workflow>({
    queryKey: workKeys[kind](workspaceId, id),
    enabled: Boolean(workspaceId && api),
    retry: false,
    queryFn: ({ signal }) => {
      const scope = { workspaceId, signal };
      if (kind === "issue") return api!.getIssue(id, scope);
      if (kind === "project") return api!.getProject(id, scope);
      return api!.getWorkflow(id, scope);
    },
  });
  if (reference.isError || !reference.data) {
    return <span className="text-muted">{t(reference.isFetching ? "loading" : "docRefHidden")}</span>;
  }
  return <>{children}</>;
}

function pastedDocId(href: string | undefined, slug: string, apiBase: string) {
  if (!href || !/^https?:\/\//i.test(href)) return;
  const link = URL.parse(href);
  if (!link || (link.origin !== globalThis.location?.origin && link.origin !== URL.parse(apiBase)?.origin)) return;
  const id = link.pathname.split("/").at(-1) ?? "";
  if (new RegExp(`^${uuid}$`).test(id) && link.pathname === paths.doc(slug, id)) return id;
}

export function Markdown({
  source, slug, members, agents, squads, projects, workflows, membersReady = true, membersTruncated = false, apiBase = "",
  headingIdPrefix, imageThumbnails = false, issueLinks, className,
}: {
  source: string;
  slug: string;
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  projects?: readonly ProjectListItem[];
  workflows?: readonly Workflow[];
  membersReady?: boolean;
  membersTruncated?: boolean;
  apiBase?: string;
  headingIdPrefix?: string;
  /** Show attached images as small thumbnails that open at full size, as in comments. */
  imageThumbnails?: boolean;
  issueLinks?: {
    resolveHref: (href: string) => string | undefined;
    render: (identifier: string, label: ReactNode, href?: string) => ReactNode;
  };
  /** Extra classes on the root, e.g. the reading rhythm of a surface. */
  className?: string;
}) {
  const normalized = source.replace(/^\uFEFF/, "");
  const api = useOptionalApi();
  const openPreviewRef = useRef<((file: PreviewFile) => void) | null>(null);
  const setPreviewing = (file: PreviewFile) => openPreviewRef.current?.(file);
  const nextHeadingSlug = createDocHeadingSlugger();
  const headingId = (node: MarkdownElement | undefined) =>
    headingIdPrefix && node ? `${headingIdPrefix}${nextHeadingSlug(plainText(node))}` : undefined;
  function link({ href, children, node }: { href?: string; children?: ReactNode; node?: MarkdownElement }) {
    if (href === allMention) {
      return <span className="rounded-control bg-info-surface px-1.5" data-mention-kind="all">@{t("chatMentionAll")}</span>;
    }
    const shorthandIdent = href?.match(issueShorthand)?.[1];
    if (shorthandIdent) {
      if (issueLinks) return issueLinks.render(shorthandIdent, children);
      return (
        <IssueHoverCard identifier={shorthandIdent} slug={slug} members={members} agents={agents}>
          <NavigationLink href={paths.issue(slug, shorthandIdent)} className="rounded-control bg-info-surface px-1.5 font-mono text-dense no-underline!"
            data-issue-shorthand={shorthandIdent} title={t("mentionIssue")}>
            {children}
          </NavigationLink>
        </IssueHoverCard>
      );
    }
    const match = href?.match(mention);
    const [, kind, identifier] = match ?? [];
    const docId = kind === "doc" ? identifier : pastedDocId(href, slug, apiBase);
    if (docId) return <DocumentChip id={docId.toLowerCase()} slug={slug} />;
    if (!kind || !identifier) {
      const issueId = href && issueLinks?.resolveHref(href);
      if (issueId && issueLinks) return issueLinks.render(issueId, children, href);
      const path = href?.match(attachment)?.[1];
      if (!path) return <ExternalLink href={href}>{children}</ExternalLink>;
      const filename = node ? plainText(node).trim() : "";
      const file = { id: path.slice("/api/attachments/".length).toLowerCase(), filename };
      return <>
        <ExternalLink href={apiBase.replace(/\/+$/, "") + path + "?download=1"} download>{children}</ExternalLink>
        {api && attachmentPreviewKind(filename) && (
          <IconButton size="sm" aria-label={t("attachmentPreviewOpen", { name: filename })} title={t("attachmentPreviewOpen", { name: filename })}
            onClick={() => setPreviewing(file)} className="ms-0.5 size-5! align-text-bottom">
            <EyeIcon />
          </IconButton>
        )}
      </>;
    }
    const id = identifier.toLowerCase();
    const label = node ? plainText(node) : "";
    const withAt = (text: string) => (text.startsWith("@") ? text : `@${text}`);
    if (kind === "issue") {
      if (issueLinks) return issueLinks.render(id, children);
      return (
        <ReferenceAccess kind="issue" id={id}><IssueHoverCard identifier={id} slug={slug} members={members} agents={agents}>
          <NavigationLink href={paths.issue(slug, id)} className="rounded-control bg-info-surface px-1.5 no-underline!"
            data-mention-kind="issue" title={t("mentionIssue")}>
            {label}
          </NavigationLink>
        </IssueHoverCard></ReferenceAccess>
      );
    }
    if (kind === "project") {
      const project = projects && indexBy(projects, lowerCaseId).get(id);
      const displayLabel = project ? withAt(project.name) : withAt(label);
      const chip = (
        <NavigationLink href={paths.project(slug, id)} className="rounded-control bg-info-surface px-1.5 no-underline!"
          data-mention-kind="project" title={t("mentionProject")}>
          {displayLabel}
        </NavigationLink>
      );
      return project ? chip : <ReferenceAccess kind="project" id={id}>{chip}</ReferenceAccess>;
    }
    if (kind === "agent") {
      const agent = agents && indexBy(agents, lowerCaseId).get(id);
      const displayLabel = agent ? withAt(agent.name) : withAt(label);
      return (
        <NavigationLink href={paths.agent(slug, id)} className="rounded-control bg-info-surface px-1.5 no-underline!"
          data-mention-kind="agent" title={t("mentionAgent")}>
          {displayLabel}
        </NavigationLink>
      );
    }
    if (kind === "squad") {
      const squad = squads && indexBy(squads, lowerCaseId).get(id);
      const displayLabel = squad ? withAt(squad.name) : withAt(label);
      return (
        <NavigationLink href={paths.squad(slug, id)} className="rounded-control bg-info-surface px-1.5 no-underline!"
          data-mention-kind="squad" title={t("mentionSquad")}>
          {displayLabel}
        </NavigationLink>
      );
    }
    if (kind === "workflow") {
      const workflow = workflows && indexBy(workflows, lowerCaseId).get(id);
      const displayLabel = workflow ? withAt(workflow.name) : withAt(label);
      const chip = (
        <span className="rounded-control bg-info-surface px-1.5" data-mention-kind="workflow" title={t("mentionWorkflow")}>
          {displayLabel}
        </span>
      );
      return workflow ? chip : <ReferenceAccess kind="workflow" id={id}>{chip}</ReferenceAccess>;
    }
    const member = indexBy(members, lowerCaseUserId).get(id);
    const former = membersReady && !membersTruncated && !member;
    const style = member ? "bg-info-surface" : former ? "bg-canvas text-muted" : "border border-divider text-muted";
    return <span className={`rounded-control px-1.5 ${style}`} title={former ? t("workflowFormerMember") : undefined}>
      {member ? `@${member.name}` : membersTruncated ? t("issueMemberUnavailable") : label}
    </span>;
  }
  const components: Components = {
    h1: ({ children, node }) => <h3 id={headingId(node)} className="scroll-mt-4 text-heading font-semibold">{children}</h3>,
    h2: ({ children, node }) => <h4 id={headingId(node)} className="scroll-mt-4 font-semibold">{children}</h4>,
    h3: ({ children, node }) => <h5 id={headingId(node)} className="scroll-mt-4 font-semibold">{children}</h5>,
    h4: SmallHeading,
    h5: SmallHeading,
    h6: SmallHeading,
    a: props => <InsideLink.Provider value={true}>{link(props)}</InsideLink.Provider>,
    img: ({ src, alt }) => {
      const url = typeof src === "string" ? src : undefined;
      const path = url?.match(attachment)?.[1];
      if (path && imageThumbnails) {
        return <MarkdownImageThumbnail src={apiBase.replace(/\/+$/, "") + path} alt={alt ?? ""}
          onOpen={() => setPreviewing({ id: path.slice(path.lastIndexOf("/") + 1), filename: alt || t("markdownImage"), image: true })} />;
      }
      return path
        ? <img src={apiBase.replace(/\/+$/, "") + path} alt={alt ?? ""} loading="lazy" className="max-h-96 max-w-full rounded-control object-contain" />
        : <ExternalLink href={url}>{alt || (url && <span className="inline-block max-w-full truncate align-bottom">{url}</span>)}</ExternalLink>;
    },
    table: MarkdownTable,
    pre: ({ children, node }) => {
      const raw = node ? plainText(node) : "";
      const language = codeBlockLanguage(node);
      if (language === "mermaid") {
        return (
          <Suspense fallback={<pre className="my-2 overflow-x-auto rounded-control border border-divider bg-canvas p-3 font-mono text-caption">{raw}</pre>}>
            <LazyMermaidDiagram source={raw} />
          </Suspense>
        );
      }
      if (language === "html" || language === "htm") return <HtmlSandboxBlock source={raw} />;
      return <CodeBlock raw={raw}>{children}</CodeBlock>;
    },
  };
  return <div className={`min-w-0 wrap-anywhere [&_a]:text-action [&_a]:underline [&_blockquote]:border-s-2 [&_blockquote]:border-border-strong
    [&_blockquote]:ps-3 [&_blockquote]:text-muted [&_code]:font-mono [&_li]:ms-5 [&_ol]:list-decimal [&_p+p]:mt-2
    [&_table]:my-2 [&_td]:border [&_td]:border-divider [&_td]:p-2
    [&_th]:border [&_th]:border-divider [&_th]:p-2 [&_ul]:list-disc ${className ?? ""}`}>
    <ReactMarkdown skipHtml disallowedElements={["sup", "section"]} remarkPlugins={[
      remarkGfm,
      remarkCjkFriendly,
      () => (tree: MarkdownNode) => {
        literalFootnotes(tree, normalized);
        linkInlineIssueRefs(tree);
      },
    ]} rehypePlugins={[
      () => (tree: { children: MarkdownElement["children"] }) => restrictMentionLinks(tree, normalized),
      [rehypeSanitize, schema],
    ]}
      urlTransform={(url, key) =>
        external.test(url) || attachment.test(url)
          || (key === "href" && (url === allMention || mention.test(url) || issueShorthand.test(url) || issueLinks?.resolveHref(url)))
          ? url : undefined} components={components}>{normalized}</ReactMarkdown>
    <PreviewHost apiBase={apiBase} openRef={openPreviewRef} />
  </div>;
}
