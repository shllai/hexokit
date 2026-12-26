import MarkdownIt from "markdown-it";

// Linear text is untrusted: raw HTML stays off, and images are not loaded.
const md = new MarkdownIt({ html: false, linkify: true }).disable("image");

md.renderer.rules.link_open = (tokens, index, options, _env, self) => {
  tokens[index].attrSet("target", "_blank");
  tokens[index].attrSet("rel", "noopener noreferrer");
  return self.renderToken(tokens, index, options);
};

export function Markdown({ source }: { source: string }) {
  return (
    <div
      className="break-words [&_a]:text-accent [&_a]:underline [&_code]:font-mono [&_h1]:font-semibold [&_h2]:font-semibold [&_h3]:font-semibold [&_li]:ml-4 [&_ol]:list-decimal [&_p]:my-1 [&_pre]:overflow-x-auto [&_pre]:rounded [&_pre]:bg-bg-inset [&_pre]:p-2 [&_ul]:list-disc"
      dangerouslySetInnerHTML={{ __html: md.render(source) }}
    />
  );
}
