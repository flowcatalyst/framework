// The theme (src/theme/theme.css) sets Nuxt UI's tokens from the ui-kit's (ui-kit/theme/tokens.css,
// the source of the values). This test fails when a value differs from the kit's, and it pins the
// contrast of the colour aliases (WCAG 2.2 AA, 4.5:1 for text). Until the kit's look of 2026-12-05 five
// light aliases were one shade darker than the kit's (owner ruling 2026-10-14), because the kit's failed
// AA; the kit's values pass now, so there is no listed difference.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { fcComponentTheme } from "../src/theme/index.ts";

const read = (relative: string): string => readFileSync(join(import.meta.dirname, relative), "utf8");
const tokens = read("../../../../ui-kit/theme/tokens.css");
const theme = read("../src/theme/theme.css");

/** Custom properties of the first block whose selector line is exactly `selector {`. */
function block(css: string, selector: string): Map<string, string> {
  const start = css.indexOf(`\n${selector} {`);
  if (start === -1) {
    throw new Error(`no "${selector} {" block`);
  }
  const end = css.indexOf("\n}", start);
  const body = css.slice(start, end).replace(/\/\*[\s\S]*?\*\//g, "");
  const result = new Map<string, string>();
  for (const match of body.matchAll(/(--[\w-]+):\s*([^;]+);/g)) {
    const [, name, value] = match;
    if (name !== undefined && value !== undefined) {
      result.set(name, value.trim());
    }
  }
  return result;
}

/** Which kit token each Nuxt UI token takes its value from. */
const FROM_KIT: Readonly<Record<string, string>> = {
  "--ui-primary": "--primary",
  "--ui-success": "--success",
  "--ui-info": "--info",
  "--ui-warning": "--warning",
  "--ui-error": "--destructive",
  "--ui-text": "--foreground",
  "--ui-text-muted": "--muted-foreground",
  "--ui-text-toned": "--subtle-foreground",
  "--ui-bg": "--card",
  "--ui-bg-muted": "--background",
  "--ui-border": "--border",
  "--ui-border-accented": "--input",
};

function channel(value: number): number {
  const c = value / 255;
  return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
}

type Rgb = readonly [number, number, number];

function rgb(hex: string): Rgb {
  return [Number.parseInt(hex.slice(1, 3), 16), Number.parseInt(hex.slice(3, 5), 16), Number.parseInt(hex.slice(5, 7), 16)];
}

function luminance(color: Rgb): number {
  return 0.2126 * channel(color[0]) + 0.7152 * channel(color[1]) + 0.0722 * channel(color[2]);
}

/** `fg` at `alpha` over `bg`, rounded as a browser does. */
function over(fg: string, alpha: number, bg: string): Rgb {
  const [fr, fg2, fb] = rgb(fg);
  const [br, bg2, bb] = rgb(bg);
  const mix = (f: number, b: number): number => Math.round(f * alpha + b * (1 - alpha));
  return [mix(fr, br), mix(fg2, bg2), mix(fb, bb)];
}

function contrast(a: Rgb, b: Rgb): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return ((hi ?? 0) + 0.05) / ((lo ?? 0) + 0.05);
}

const round = (value: number): number => Math.round(value * 100) / 100;

describe("theme.css starts from ui-kit/theme/tokens.css", () => {
  for (const [scheme, selector] of [["light", ":root"], ["dark", ".dark"]] as const) {
    it(`${scheme}: every Nuxt UI token is the kit's value`, () => {
      const kit = block(tokens, selector);
      const ours = block(theme, selector);
      for (const [ui, kitName] of Object.entries(FROM_KIT)) {
        const value = ours.get(ui);
        expect(value, `${scheme} ${ui}`).toBeDefined();
        expect(value, `${scheme} ${ui} = kit ${kitName}`).toBe(kit.get(kitName));
      }
    });
  }

  it("the navy and accent palette is the kit's", () => {
    const kit = block(tokens, "@theme inline");
    const ours = [...block(theme, "@theme")].filter(([name]) => name.startsWith("--color-"));
    expect(ours.length).toBe(14);
    for (const [name, value] of ours) {
      expect(value, name).toBe(kit.get(name));
    }
  });
});

describe("contrast of the colour aliases (WCAG AA, 4.5:1)", () => {
  const aliases = ["--ui-primary", "--ui-success", "--ui-info", "--ui-warning", "--ui-error"] as const;
  const light = block(theme, ":root");
  const dark = block(theme, ".dark");
  const color = (map: Map<string, string>, name: string): string => map.get(name) ?? "#000000";

  it("light: white on the fill (solid buttons and badges) and the colour as text on white (links, outline)", () => {
    // Text of the colour at 90 % opacity (Nuxt UI's alert description) is not used: fcComponentTheme
    // draws alert descriptions at full opacity (success and warning would read 4.17 and 4.42).
    for (const alias of aliases) {
      const fill = color(light, alias);
      expect(round(contrast(rgb("#ffffff"), rgb(fill))), alias).toBeGreaterThanOrEqual(4.5);
    }
  });

  it("dark: the colour as text on the card (--ui-bg) and on its 10 % tint", () => {
    const card = color(dark, "--ui-bg");
    for (const alias of aliases) {
      const fg = color(dark, alias);
      expect(round(contrast(rgb(fg), rgb(card))), alias).toBeGreaterThanOrEqual(4.5);
      expect(round(contrast(rgb(fg), over(fg, 0.1, card))), `${alias} on its tint`).toBeGreaterThanOrEqual(4.5);
    }
  });

  it("light, text on the colour's own 10 % tint (soft and subtle variants): the alias stays below AA for success and warning", () => {
    // The kit's own soft tags take a darker text for the same reason (its --fc-tag-*-fg). The ratios are pinned
    // so a change of the tokens shows here; FwStatusBadge (and any UBadge) gets the darker text shade
    // from fcComponentTheme.badge, checked by the next test.
    const ratios = Object.fromEntries(aliases.map((alias) => {
      const fg = color(light, alias);
      return [alias, round(contrast(rgb(fg), over(fg, 0.1, "#ffffff")))];
    }));
    expect(ratios).toEqual({ "--ui-primary": 4.69, "--ui-success": 4.35, "--ui-info": 4.86, "--ui-warning": 4.03, "--ui-error": 4.72 });
  });

  it("light, soft and subtle badges of success and warning use a darker text shade that passes AA (friction F20)", () => {
    const shades: Record<string, { text: string; alias: string }> = {
      "text-green-800": { text: "#166534", alias: "--ui-success" },
      "text-orange-800": { text: "#9a3412", alias: "--ui-warning" },
    };
    const overrides = fcComponentTheme.badge.compoundVariants;
    expect(overrides.map((o) => `${o.color}/${o.variant}`).sort()).toEqual(["success/soft", "success/subtle", "warning/soft", "warning/subtle"]);
    for (const override of overrides) {
      const lightClass = override.class.split(" ")[0] ?? "";
      const shade = shades[lightClass];
      expect(shade, `${override.color}: ${lightClass}`).toBeDefined();
      if (shade === undefined) {
        continue;
      }
      const tintBase = color(light, shade.alias);
      // The tint, and the hovered row (bg-muted) under it, are the two backgrounds a badge sits on.
      expect(round(contrast(rgb(shade.text), over(tintBase, 0.1, "#ffffff"))), lightClass).toBeGreaterThanOrEqual(4.5);
      expect(round(contrast(rgb(shade.text), over(tintBase, 0.1, color(light, "--ui-bg-muted")))), `${lightClass} on a hovered row`).toBeGreaterThanOrEqual(4.5);
      expect(override.class).toContain(`dark:text-${override.color}`);
    }
  });
});
