export interface IChunkImageRef {
  image_id: string;
  text_offset: number;
  caption?: string;
  page?: number;
  positions?: number[][];
  parent_table_id?: string;
  row_index?: number;
  column_index?: number;
  media_order?: number;
}
