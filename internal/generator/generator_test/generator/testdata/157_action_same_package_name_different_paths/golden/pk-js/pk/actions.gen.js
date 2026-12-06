import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function repoGithubGet(input) {
  return createActionBuilder("repo.GithubGet", input);
}
export function repoGitlabGet(input) {
  return createActionBuilder("repo.GitlabGet", input);
}
export const action = {
  repo: {
    GithubGet: repoGithubGet,
    GitlabGet: repoGitlabGet
  }
};
registerActionFunction("repo.GithubGet", repoGithubGet);
registerActionFunction("repo.GitlabGet", repoGitlabGet);
