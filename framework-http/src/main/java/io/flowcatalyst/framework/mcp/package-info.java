/**
 * Some of an application's typed operations served to agents as tools of the Model Context Protocol
 * (MCP contract, {@code docs/contracts/mcp.md}): {@link io.flowcatalyst.framework.mcp.McpModule} and
 * {@link io.flowcatalyst.framework.mcp.McpTool}. A tool call runs the operation's own route in
 * process; the endpoint speaks the protocol itself, with no MCP SDK.
 */
@NullMarked
package io.flowcatalyst.framework.mcp;

import org.jspecify.annotations.NullMarked;
