// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

using System.Collections.Generic;

namespace Jellyfin.Plugin.JellyfinEnhanced.Configuration
{
    public enum Mode
    {
        Plain,
        Fancy = 2,
    }

    public class Panel
    {
        public string Title { get; set; } = "Panel";

        public Margins? Margins { get; set; }
    }

    public class Margins
    {
        public int? Top { get; set; }

        public string[]? Sides { get; set; } = Array.Empty<string>();
    }

    public class RuleBase
    {
        public bool Enabled { get; set; } = true;
    }

    public class Rule : RuleBase
    {
        public string Name { get; set; } = "";

        public string Key { get; set; } = "";

        public Margins Margins { get; set; } = new();
    }

    public static class RuleLimits
    {
        public const int Max = 20;
    }
}
