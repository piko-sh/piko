import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function filesUpload(input) {
  return createActionBuilder("files.Upload", input);
}
export const action = {
  files: {
    Upload: filesUpload
  }
};
registerActionFunction("files.Upload", filesUpload);
