import { defineConfig } from 'vitepress'

// VitePress configuration for the planwerk-agent documentation site.
//
// The site is organized along the Diátaxis framework
// (https://diataxis.fr/): Tutorials (learning), How-to guides (tasks),
// Reference (lookup), and Explanation (understanding). The `base` must match the
// GitHub Pages project path (https://planwerk.github.io/planwerk-agent/), which
// is derived from the repository name; without a matching base the asset and
// link URLs 404 on the published site.
export default defineConfig({
  title: 'planwerk-agent',
  description:
    'AI-powered code review and codebase analysis for GitHub repositories.',
  base: '/planwerk-agent/',
  cleanUrls: true,
  lastUpdated: true,

  themeConfig: {
    nav: [
      { text: 'Tutorials', link: '/tutorials/' },
      { text: 'How-to', link: '/how-to/' },
      { text: 'Reference', link: '/reference/' },
      { text: 'Explanation', link: '/explanation/' },
    ],

    sidebar: {
      '/tutorials/': [
        {
          text: 'Tutorials',
          items: [
            { text: 'Overview', link: '/tutorials/' },
            { text: 'Getting started', link: '/tutorials/getting-started' },
            {
              text: 'From repo to GitHub issues',
              link: '/tutorials/from-repo-to-issues',
            },
            {
              text: 'Draft to implement',
              link: '/tutorials/draft-to-implement',
            },
          ],
        },
      ],
      '/how-to/': [
        {
          text: 'How-to guides',
          items: [
            { text: 'Overview', link: '/how-to/' },
            { text: 'Review a pull request', link: '/how-to/review-a-pr' },
            {
              text: 'Review a change interactively',
              link: '/how-to/review-a-change-interactively',
            },
            {
              text: 'Analyze a repository',
              link: '/how-to/analyze-a-repository',
            },
            { text: 'Audit a codebase', link: '/how-to/audit-a-codebase' },
            {
              text: 'Audit a codebase interactively',
              link: '/how-to/audit-a-codebase-interactively',
            },
            { text: 'Check feature gaps', link: '/how-to/check-feature-gaps' },
            { text: 'Use the skills', link: '/how-to/use-the-skills' },
            { text: 'Draft an issue', link: '/how-to/draft-an-issue' },
            { text: 'Elaborate an issue', link: '/how-to/elaborate-an-issue' },
            {
              text: 'Plan a codebase cleanup',
              link: '/how-to/plan-a-codebase-cleanup',
            },
            { text: 'Split a Meta Issue', link: '/how-to/split-a-meta-issue' },
            {
              text: "Settle a Meta Issue's decisions",
              link: '/how-to/settle-meta-issue-decisions',
            },
            { text: 'Revisit an issue', link: '/how-to/revisit-an-issue' },
            { text: 'Clarify an issue', link: '/how-to/clarify-an-issue' },
            {
              text: 'Humanize documentation',
              link: '/how-to/humanize-documentation',
            },
            { text: 'Generate a prompt', link: '/how-to/generate-a-prompt' },
            { text: 'Implement an issue', link: '/how-to/implement-an-issue' },
            {
              text: 'Implement an issue interactively',
              link: '/how-to/implement-an-issue-interactively',
            },
            { text: 'Ship a Meta Issue', link: '/how-to/ship-a-meta-issue' },
            { text: 'Diagnose a reported bug', link: '/how-to/diagnose-a-bug' },
            { text: 'Fix failing checks', link: '/how-to/fix-failing-checks' },
            { text: 'Rebase a PR', link: '/how-to/rebase-a-pr' },
            {
              text: 'Rebase a PR interactively',
              link: '/how-to/rebase-a-pr-interactively',
            },
            {
              text: "Restructure a branch's commits",
              link: '/how-to/restructure-a-branch',
            },
            {
              text: 'Address review comments',
              link: '/how-to/address-review-comments',
            },
            { text: 'Use local mode', link: '/how-to/use-local-mode' },
            {
              text: 'Use impeccable for UI work',
              link: '/how-to/use-impeccable-for-ui-work',
            },
            {
              text: 'Use diagram-design for diagrams',
              link: '/how-to/use-diagram-design-for-diagrams',
            },
            {
              text: 'Use the GitHub Action',
              link: '/how-to/use-the-github-action',
            },
            {
              text: 'Install completions & man pages',
              link: '/how-to/install-completions-and-man-pages',
            },
            { text: 'Build from source', link: '/how-to/build-from-source' },
            {
              text: 'Write review patterns',
              link: '/how-to/write-review-patterns',
            },
            {
              text: 'Use the GitHub Wiki',
              link: '/how-to/use-the-github-wiki',
            },
            {
              text: 'Bootstrap the project memory',
              link: '/how-to/bootstrap-the-project-memory',
            },
            {
              text: 'Mirror a repository',
              link: '/how-to/mirror-a-repository',
            },
            {
              text: 'Search the mirror',
              link: '/how-to/search-the-mirror',
            },
            {
              text: 'Extract review patterns',
              link: '/how-to/extract-review-patterns',
            },
            {
              text: 'Sync the wiki',
              link: '/how-to/sync-the-wiki',
            },
            {
              text: 'Customize the domain sweep',
              link: '/how-to/customize-the-domain-sweep',
            },
            {
              text: 'Customize the review checklist',
              link: '/how-to/customize-the-review-checklist',
            },
            {
              text: 'Configure the project',
              link: '/how-to/configure-the-project',
            },
          ],
        },
      ],
      '/reference/': [
        {
          text: 'Reference',
          items: [
            { text: 'Overview', link: '/reference/' },
            { text: 'CLI', link: '/reference/cli' },
            { text: 'Configuration file', link: '/reference/configuration' },
            { text: 'Review patterns', link: '/reference/review-patterns' },
            { text: 'Output format', link: '/reference/output-format' },
            { text: 'GitHub Action', link: '/reference/github-action' },
            {
              text: 'Environment variables & exit codes',
              link: '/reference/environment-variables',
            },
            {
              text: 'Project structure',
              link: '/reference/project-structure',
            },
          ],
        },
      ],
      '/explanation/': [
        {
          text: 'Explanation',
          items: [
            { text: 'Overview', link: '/explanation/' },
            {
              text: 'Concept & architecture',
              link: '/explanation/concept',
            },
            {
              text: 'Review methodology',
              link: '/explanation/review-methodology',
            },
            { text: 'Caching model', link: '/explanation/caching' },
            {
              text: 'Design decisions',
              link: '/explanation/design-decisions',
            },
            {
              text: 'Prompt-design doctrine',
              link: '/explanation/prompt-design',
            },
            { text: 'Roadmap', link: '/explanation/roadmap' },
          ],
        },
      ],
    },

    search: {
      provider: 'local',
    },

    socialLinks: [
      {
        icon: 'github',
        link: 'https://github.com/planwerk/planwerk-agent',
      },
    ],

    editLink: {
      pattern:
        'https://github.com/planwerk/planwerk-agent/edit/main/docs/:path',
      text: 'Edit this page on GitHub',
    },
  },
})
