import { paths, type Member } from "@baton/core";
import ReactMarkdown, { type Components } from "react-markdown";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import remarkGfm from "remark-gfm";
import type { ReactNode } from "react";
import { t } from "../i18n";

const uuid = "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}";
const mention = new RegExp(`^mention://(member|issue|agent|squad)/(${uuid})$`, "i");
const attachment = new RegExp(`^(/api/attachments/${uuid})(?:\\?download=1)?$`);
const origin = /^https?:\/\/[^/?#]+/i;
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

export function Markdown({ source, slug, members, apiBase = "" }: {
  source: string;
  slug: string;
  members: readonly Member[];
  apiBase?: string;
}) {
  const components: Components = {
    a: ({ href, children }) => {
      const match = href?.match(mention);
      const [, kind, identifier] = match ?? [];
      if (!kind || !identifier) {
        const path = href?.match(attachment)?.[1];
        return <ExternalLink href={path ? apiBase.replace(/\/+$/, "") + path + "?download=1" : href}
          download={!!path}>{children}</ExternalLink>;
      }
      const type = kind.toLowerCase();
      const id = identifier.toLowerCase();
      if (type === "issue") return <a href={paths.issue(slug, id)}>{children}</a>;
      const member = type === "member" ? members.find(person => person.userId.toLowerCase() === id) : undefined;
      const former = type === "member" && !member;
      return <span
        className={former ? "rounded-control bg-canvas px-1.5 text-muted" : "rounded-control bg-info-surface px-1.5"}
        title={former ? t("workflowFormerMember") : undefined}
      >{member ? `@${member.name}` : children}</span>;
    },
    img: ({ src, alt }) => {
      const url = typeof src === "string" ? src : undefined;
      const path = url?.match(attachment)?.[1];
      return path
        ? <img src={apiBase.replace(/\/+$/, "") + path} alt={alt ?? ""} loading="lazy" className="max-h-96 max-w-full rounded-control object-contain" />
        : <ExternalLink href={url}>{alt}</ExternalLink>;
    },
    table: ({ children }) => <div className="overflow-x-auto"><table>{children}</table></div>,
  };
  return <div className="min-w-0 wrap-anywhere [&_a]:text-action [&_a]:underline [&_blockquote]:border-s [&_blockquote]:border-divider
    [&_blockquote]:ps-3 [&_li]:ms-5 [&_ol]:list-decimal [&_p+p]:mt-2 [&_pre]:my-2 [&_pre]:overflow-x-auto
    [&_pre]:rounded-control [&_pre]:bg-canvas [&_pre]:p-3 [&_table]:my-2 [&_td]:border [&_td]:border-divider [&_td]:p-2
    [&_th]:border [&_th]:border-divider [&_th]:p-2 [&_ul]:list-disc">
    <ReactMarkdown skipHtml remarkPlugins={[remarkGfm]} rehypePlugins={[[rehypeSanitize, schema]]}
      urlTransform={(url, key) => {
        if (key === "href" && attachment.test(url.replace(origin, "")) && origin.test(url)) return undefined;
        return external.test(url) || attachment.test(url) || (key === "href" && mention.test(url)) ? url : undefined;
      }} components={components}>{source}</ReactMarkdown>
  </div>;
}
