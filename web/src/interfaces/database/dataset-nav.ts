export interface DatasetNavNode {
  name: string;
  description: string;
  doc_count: number;
  type: string;
  doc_id?: string;
  has_children: boolean;
  keywords?: string[];
  entities?: string[];
  graph_content?: string;
  /**
   * Tree edge: the parent cluster's name ("root" for a depth-0 cluster). A
   * keyword search returns the hits together with the cluster path above them,
   * so the flat list nests into one tree per root cluster.
   */
  parent_kwd?: string;
  /** Keyword-search hit marker; the path rows returned with it are not hits. */
  matched?: boolean;
  /**
   * Which half of a document matched a keyword search: its own summary ("doc"),
   * one of its structure-graph chapters ("chapter"), or both ("both"). Set on
   * document hits only. A hit's chapter tree is pruned to the chapters that
   * matched, so this decides whether the document row itself is marked — yes for
   * "doc"/"both", no for "chapter" (the marked rows are the chapters then).
   */
  match_kind?: DatasetNavMatchKind;
  /**
   * Lowercased names of the structure chapters the keywords matched, set on
   * "chapter"/"both" hits only. The structure response itself carries no
   * per-chapter match flags (it is fetched unfiltered), so the tree marks these
   * rows from these names, renders each matched chapter's branch whole and keeps
   * only the ancestors that reach it. A "doc"-only hit has none, and expands to
   * its whole chapter tree.
   */
  matched_chapters?: string[];
}

export type DatasetNavMatchKind = 'doc' | 'chapter' | 'both';

export interface DatasetNavList {
  /**
   * Cluster count: the depth-0 clusters when browsing, or the clusters the hits
   * landed in when searching. The nav tree header shows it in both modes, so a
   * search never re-purposes that heading as a document count.
   */
  total: number;
  items: DatasetNavNode[];
}
