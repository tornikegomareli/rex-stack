<h1 align="center">Agent monitor</h1>

<h3 align="center">A part of <a href="../README.md">rex-stack</a>, for Rex.</h3>

<p align="center">
  <img src="../.github/assets/film-monitor.png" width="100%" alt="The agent monitor beside Claude Code, with the machine's CPU and memory by agent and the agent's MCP servers" />
</p>

What every agent in Rex uses of the machine: CPU, memory, power, network and disk of each agent and every process it started, the ports they listen on, and a way to end them.

```sh
rexd install tornikegomareli/rex-stack/monitor
```

Key: `ctrl+alt+shift+m`, or the leader and then `m`. Installing one part needs rexd 0.4.0 or later.

[rex-stack's README](../README.md#agent-monitor) has everything this part does, its keys and its options. `rexd install tornikegomareli/rex-stack` installs every part.
