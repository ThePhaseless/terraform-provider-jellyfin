// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

// A made-up configuration class in the shape enhancedgen reads. Nothing here
// comes from the Jellyfin Enhanced source.

using System.Collections.Generic;
using System.Text.Json.Serialization;

namespace Jellyfin.Plugin.JellyfinEnhanced.Configuration
{
    public class PluginConfiguration : BasePluginConfiguration
    {
        public PluginConfiguration()
        {
            // The constructor wins over the initializer below.
            Delay = 250;
            Greeting = "Hi \"there\" { not a block }";
            Ratio = 0.5f;
            Rules = new List<Rule>
            {
                new Rule { Name = "first" },
            };
            Panel = null;
        }

        /* A block comment with "quotes" and { braces }. */
        public int Delay { get; set; } = 100;

        public string Greeting { get; set; } = string.Empty;

        public double Ratio { get; set; }

        public long Stamp { get; set; } = 1_000L;

        public bool? Maybe { get; set; }

        public string Path { get; set; } = @"C:\Media\""quoted""";

        public string TMDB_API_KEY { get; set; } = "";

        public string ServiceToken { get; set; }

        public List<string> ServerKeys { get; set; } = new List<string>();

        public int[] Ports { get; set; } = new int[0];

        [JsonPropertyName("RenamedFlag")]
        public bool OriginalFlag { get; set; } = true;

        [JsonIgnore]
        public string Hidden { get; set; }

        public Mode Style { get; set; }

        public Panel? Panel { get; set; }

        public List<Rule> Rules { get; set; } // trailing comment { ;

        public Dictionary<string, int> Counts { get; set; }

        public static string Shared { get; set; }

        public string ReadOnly { get; }

        public string Guarded { get; private set; }

        public string Label => $"{Greeting} {(Delay > 0 ? "on" : "off")}";

        private enum Inner { One, Two }

        public string Describe()
        {
            var brace = '{';
            return $"{{{Greeting}}}" + brace;
        }
    }
}
