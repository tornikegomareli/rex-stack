// Draws a json-render spec as a TUI in a Rex pane, and lets the agent that
// opened it read and use it over MCP. rexstack tui runs it.
//
//   node app.ts check SPEC          prints the problems in a spec
//   node app.ts show NAME SPEC OUT  draws a spec, and writes the outcome to OUT
//   node app.ts mcp NAME            the MCP server for the TUI named NAME
//   node app.ts prompt              how to write a spec
import { readFileSync, writeFileSync } from "node:fs";
import { defineCatalog, formatSpecIssues, validateSpec, type Spec } from "@json-render/core";
import { createSession, runTui } from "@json-render/tui";
import { schema, standardComponentDefinitions } from "@json-render/tui/server";
import { agentServer } from "tui/agent";

const catalog = defineCatalog(schema, { components: standardComponentDefinitions, actions: {} });

// load reads a spec: one JSON object, or JSON patches one a line, as the
// prompt asks for.
async function load(path: string): Promise<Spec | null> {
  const text = readFileSync(path, "utf8");
  try {
    const spec = JSON.parse(text);
    if (spec && typeof spec === "object" && "root" in spec) {
      return spec;
    }
  } catch {
    // Not one object, so patches.
  }
  const session = createSession();
  await session.consumeStream(
    (async function* () {
      yield text.endsWith("\n") ? text : `${text}\n`;
    })(),
  );
  return session.spec;
}

function problems(spec: Spec | null): string[] {
  if (!spec) {
    return ["the file has no spec: no JSON object with a root, and no patches"];
  }
  const found = catalog.validate(spec);
  if (!found.success) {
    return found.error?.issues.map((i) => `${i.path.join(".")}: ${i.message}`) ?? ["not a valid spec"];
  }
  const issues = validateSpec(spec);
  return issues.valid ? [] : [formatSpecIssues(issues.issues)];
}

const [command, ...args] = process.argv.slice(2);

if (command === "check") {
  const found = problems(await load(args[0]));
  if (found.length > 0) {
    process.stderr.write(`${found.join("\n")}\n`);
    process.exit(1);
  }
} else if (command === "show") {
  const [name, path, out] = args;
  const app = runTui({
    spec: await load(path),
    mouse: true,
    agent: agentServer({ name, allow: () => true }),
  });
  const outcome = await app.done();
  writeFileSync(out, JSON.stringify(outcome));
  process.exit(outcome.exitCode);
} else if (command === "mcp") {
  // tui/agent serves MCP when the first argument is "mcp".
  agentServer({ name: args[0], allow: () => true }).serve();
} else if (command === "prompt") {
  process.stdout.write(`${catalog.prompt()}\n`);
} else {
  process.stderr.write("usage: app.ts check SPEC | show NAME SPEC OUT | mcp NAME | prompt\n");
  process.exit(2);
}
