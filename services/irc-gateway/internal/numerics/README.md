# IRC numeric catalog

The gateway accepts every three-digit reply from `000` through `999`. The bundled table contains 498 codes with documented assignments. Other codes retain their number in both the journal and the viewer. Multiple implementations can assign different meanings to the same number.

Each tab-separated row in `catalog.tsv` contains the three-digit code, the Solanum name (or `-`), and all known symbolic names. Solanum takes precedence for Libera. A code with conflicting names and no Solanum assignment is labeled ambiguous. Human-readable summaries for common replies live in `catalog.go`.

The assignments come from the public-domain ircdocs registry and Solanum’s numeric definitions at the revisions linked here. [ircdocs registry](https://github.com/ircdocs/irc-defs/blob/2dfd8956df1824e733022038fbac873f6b1ac03f/_data/numerics.yaml) · [Solanum definitions](https://github.com/solanum-ircd/solanum/blob/b87fc7bb9c4b6a1c0e604adebb95b8096feb7c34/include/numeric.h)
