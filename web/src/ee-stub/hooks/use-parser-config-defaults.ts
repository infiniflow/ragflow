/**
 * Enterprise seam for the parser-config defaults a version diff compares
 * against. The enterprise build supplies the operator tabs' starting values so
 * the server can tell "the form preset this" from "the user chose it"; the
 * open-source build keeps no version history, so the save carries no defaults
 * at all.
 */
export const useParserConfigDefaults: (
  _operatorNodes: unknown[],
  _components?: unknown,
) => Record<string, any> | undefined = () => undefined;
