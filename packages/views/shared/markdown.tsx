import {
  createDocHeadingSlugger, paths, type Agent, type Member, type ProjectListItem, type Squad, type Workflow,
} from "@baton/core";
import { CheckIcon, CopyIcon, useCopy } from "@baton/ui";
import ReactMarkdown, { type Components, type ExtraProps } from "react-markdown";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import remarkGfm from "remark-gfm";
import type { ReactNode } from "react";
import { t } from "../i18n";
import { NavigationLink } from "../platform/navigation";
import { indexBy } from "./actor-directory";

// Mention links may carry upper-case ids, so lookups compare ids case-insensitively.
const lowerCaseId = (item: { id: string }) => item.id.toLowerCase();
const lowerCaseUserId = (member: Member) => member.userId.toLowerCase();

const uuid = "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}";
const mention = new RegExp(`^mention://(member|issue|agent|squad|project|workflow)/(${uuid})$`);
const attachment = new RegExp(`^(/api/attachments/${uuid})(?:\\?download=1)?$`);
const external = /^(?:https?|mailto):/i;

const schema = {
  ...defaultSchema,
  protocols: { ...defaultSchema.protocols, href: ["http", "https", "mailto", "mention"], src: ["http", "https", "mailto"] },
};

function ExternalLink({ href, children, download }: { href?: string; children: ReactNode; download?: boolean }) {
  return href && (download || external.test(href))
    ? <a href={href} rel="noopener noreferrer" target="_blank">{children}</a>
    : <>{children}</>;
}

type MarkdownElement = NonNullable<ExtraProps["node"]>;

function plainText(node: MarkdownElement["children"][number]): string {
  if (node.type === "text") return node.value;
  if (node.type !== "element") return "";
  if (node.tagName === "img") return typeof node.properties.alt === "string" ? node.properties.alt : "";
  return node.children.map(plainText).join("");
}

function containsImage(node: MarkdownElement["children"][number]): boolean {
  return node.type === "element" && (node.tagName === "img" || node.children.some(containsImage));
}

function restrictMentionLinks(parent: { children: MarkdownElement["children"] }, source: string) {
  parent.children = parent.children.map(child => {
    if (child.type !== "element") return child;
    const href = child.properties.href;
    if (child.tagName === "a" && typeof href === "string" && /^mention:/i.test(href)) {
      const start = child.position?.start.offset;
      const end = child.position?.end.offset;
      const raw = start === undefined || end === undefined ? "" : source.slice(start, end);
      const kind = href.match(mention)?.[1];
      const suffix = `](${href})`;
      const label = raw.slice(1, -suffix.length);
      // A delimiter is unescaped after an even number of backslashes, including zero.
      const invalidLabel = /(?<!\\)(?:\\\\)*(?:\]|!\[)/.test(label) || child.children.some(containsImage);
      // The parsed URL alone loses the distinction between inline links and other Markdown forms.
      if (!kind || !raw.startsWith("[") ||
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
  position?: { start: { offset?: number }; end: { offset?: number } };
  children?: MarkdownNode[];
};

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
          aria-label={t(copied ? "chatCodeCopied" : "chatCopyCode")}
        >
          {copied ? <CheckIcon /> : <CopyIcon />}
          <span>{t(copied ? "chatCodeCopied" : "chatCopyCode")}</span>
        </button>
      )}
    </div>
  );
}

export function Markdown({
  source, slug, members, agents, squads, projects, workflows, membersReady = true, membersTruncated = false, apiBase = "",
  headingIdPrefix,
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
}) {
  const normalized = source.replace(/^\uFEFF/, "");
  const nextHeadingSlug = createDocHeadingSlugger();
  const headingId = (node: MarkdownElement | undefined) =>
    headingIdPrefix && node ? `${headingIdPrefix}${nextHeadingSlug(plainText(node))}` : undefined;
  const components: Components = {
    h1: ({ children, node }) => <h3 id={headingId(node)} className="scroll-mt-4 text-heading font-semibold">{children}</h3>,
    h2: ({ children, node }) => <h4 id={headingId(node)} className="scroll-mt-4 font-semibold">{children}</h4>,
    h3: ({ children, node }) => <h5 id={headingId(node)} className="scroll-mt-4 font-semibold">{children}</h5>,
    h4: SmallHeading,
    h5: SmallHeading,
    h6: SmallHeading,
    a: ({ href, children, node }) => {
      const match = href?.match(mention);
      const [, kind, identifier] = match ?? [];
      if (!kind || !identifier) {
        const path = href?.match(attachment)?.[1];
        return <ExternalLink href={path ? apiBase.replace(/\/+$/, "") + path + "?download=1" : href}
          download={!!path}>{children}</ExternalLink>;
      }
      const id = identifier.toLowerCase();
      const label = node ? plainText(node) : "";
      const withAt = (text: string) => (text.startsWith("@") ? text : `@${text}`);
      if (kind === "issue") {
        return (
          <NavigationLink href={paths.issue(slug, id)} className="rounded-control bg-info-surface px-1.5 no-underline!"
            data-mention-kind="issue" title={t("mentionIssue")}>
            {label}
          </NavigationLink>
        );
      }
      if (kind === "project") {
        const project = projects && indexBy(projects, lowerCaseId).get(id);
        const displayLabel = project ? withAt(project.name) : withAt(label);
        return (
          <NavigationLink href={paths.project(slug, id)} className="rounded-control bg-info-surface px-1.5 no-underline!"
            data-mention-kind="project" title={t("mentionProject")}>
            {displayLabel}
          </NavigationLink>
        );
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
        return (
          <span className="rounded-control bg-info-surface px-1.5" data-mention-kind="workflow" title={t("mentionWorkflow")}>
            {displayLabel}
          </span>
        );
      }
      const member = indexBy(members, lowerCaseUserId).get(id);
      const former = membersReady && !membersTruncated && !member;
      const style = member ? "bg-info-surface" : former ? "bg-canvas text-muted" : "border border-divider text-muted";
      return <span className={`rounded-control px-1.5 ${style}`} title={former ? t("workflowFormerMember") : undefined}>
        {member ? `@${member.name}` : membersTruncated ? t("issueMemberUnavailable") : label}
      </span>;
    },
    img: ({ src, alt }) => {
      const url = typeof src === "string" ? src : undefined;
      const path = url?.match(attachment)?.[1];
      return path
        ? <img src={apiBase.replace(/\/+$/, "") + path} alt={alt ?? ""} loading="lazy" className="max-h-96 max-w-full rounded-control object-contain" />
        : <ExternalLink href={url}>{alt || (url && <span className="inline-block max-w-full truncate align-bottom">{url}</span>)}</ExternalLink>;
    },
    table: ({ children }) => <div className="overflow-x-auto"><table>{children}</table></div>,
    pre: ({ children, node }) => <CodeBlock raw={node ? plainText(node) : ""}>{children}</CodeBlock>,
  };
  return <div className="min-w-0 wrap-anywhere [&_a]:text-action [&_a]:underline [&_blockquote]:border-s-2 [&_blockquote]:border-border-strong
    [&_blockquote]:ps-3 [&_blockquote]:text-muted [&_code]:font-mono [&_li]:ms-5 [&_ol]:list-decimal [&_p+p]:mt-2
    [&_table]:my-2 [&_td]:border [&_td]:border-divider [&_td]:p-2
    [&_th]:border [&_th]:border-divider [&_th]:p-2 [&_ul]:list-disc">
    <ReactMarkdown skipHtml disallowedElements={["sup", "section"]} remarkPlugins={[remarkGfm, () => (tree: MarkdownNode) => literalFootnotes(tree, normalized)]} rehypePlugins={[
      () => (tree: { children: MarkdownElement["children"] }) => restrictMentionLinks(tree, normalized),
      [rehypeSanitize, schema],
    ]}
      urlTransform={(url, key) =>
        external.test(url) || attachment.test(url) || (key === "href" && mention.test(url)) ? url : undefined} components={components}>{normalized}</ReactMarkdown>
  </div>;
}
