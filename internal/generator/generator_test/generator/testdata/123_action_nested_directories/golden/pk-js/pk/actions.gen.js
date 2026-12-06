import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function usersDelete(input) {
  return createActionBuilder("users.Delete", input);
}
export function usersUpdate(input) {
  return createActionBuilder("users.Update", input);
}
export const action = {
  users: {
    Delete: usersDelete,
    Update: usersUpdate
  }
};
registerActionFunction("users.Delete", usersDelete);
registerActionFunction("users.Update", usersUpdate);
