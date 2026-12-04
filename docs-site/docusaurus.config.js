// @ts-check
import {themes as prismThemes} from 'prism-react-renderer';

/** @type {import('@docusaurus/types').Config} */
const config = {
  title: 'Nira Chain',
  tagline: 'Protocol, node and API documentation',
  clientModules: [require.resolve('./src/d3-transition.js')],
  favicon: 'img/favicon.ico',
  future: {v4: true},
  url: 'https://docs.nirachain.example',
  baseUrl: '/',
  onBrokenLinks: 'throw',
  markdown: {mermaid: true, hooks: {onBrokenMarkdownLinks: 'warn'}},
  themes: ['@docusaurus/theme-mermaid'],
  i18n: {defaultLocale: 'en', locales: ['en']},

  presets: [
    [
      'classic',
      /** @type {import('@docusaurus/preset-classic').Options} */
      ({
        docs: {sidebarPath: './sidebars.js', routeBasePath: 'docs'},
        blog: false,
        theme: {customCss: './src/css/custom.css'},
      }),
    ],
  ],

  themeConfig:
    /** @type {import('@docusaurus/preset-classic').ThemeConfig} */
    ({
      colorMode: {respectPrefersColorScheme: true},
      navbar: {
        title: 'Nira Chain',
        logo: {alt: 'Nira Chain', src: 'img/logo.svg'},
        items: [
          {type: 'docSidebar', sidebarId: 'docs', position: 'left', label: 'Docs'},
          {to: '/docs/how-it-works/overview', label: 'How Nira works', position: 'left'},
          {to: '/docs/getting-started/quickstart-localnet', label: 'Quickstart', position: 'left'},
          {to: '/docs/validators/become-a-validator', label: 'Validators', position: 'left'},
          {to: '/docs/api/rest-api', label: 'API', position: 'left'},
        ],
      },
      footer: {
        style: 'dark',
        links: [
          {
            title: 'Learn',
            items: [
              {label: 'Introduction', to: '/docs/intro'},
              {label: 'How Nira works', to: '/docs/how-it-works/overview'},
              {label: 'Checkpoint finality', to: '/docs/how-it-works/checkpoint-finality'},
            ],
          },
          {
            title: 'Run',
            items: [
              {label: 'Run a node', to: '/docs/run-a-node/build-and-install'},
              {label: 'Become a validator', to: '/docs/validators/become-a-validator'},
              {label: 'Monitoring', to: '/docs/validators/monitoring'},
            ],
          },
          {
            title: 'Build',
            items: [
              {label: 'JSON-RPC', to: '/docs/developers/json-rpc'},
              {label: 'System contracts', to: '/docs/developers/system-contracts'},
              {label: 'REST API', to: '/docs/api/rest-api'},
            ],
          },
        ],
        copyright: `Nira Chain documentation · ${new Date().getFullYear()}`,
      },
      prism: {
        theme: prismThemes.github,
        darkTheme: prismThemes.dracula,
        additionalLanguages: ['bash', 'solidity', 'json', 'toml', 'go'],
      },
    }),
};

export default config;
