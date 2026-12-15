export interface IChunkImageRef {
  image_id: string;
  text_offset: number;
  caption?: string;
  page?: number;
  positions?: number[][];
  row_index?: number;
  column_index?: number;
}
