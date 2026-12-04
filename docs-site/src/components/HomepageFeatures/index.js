import clsx from 'clsx';
import Heading from '@theme/Heading';
import Link from '@docusaurus/Link';
import styles from './styles.module.css';

const FeatureList = [
  {title: 'How Nira works', to: '/docs/how-it-works/overview',
   description: 'The protocol from first principles: node architecture, consensus, validator registry, epochs, committee selection, randomness, checkpoint finality, rewards and the security model.'},
  {title: 'Quickstart', to: '/docs/getting-started/quickstart-localnet',
   description: 'Build nirad and run a local multi-validator network in Docker.'},
  {title: 'Run a node', to: '/docs/run-a-node/requirements',
   description: 'Hardware, installation, configuration and service setup for full and RPC nodes.'},
  {title: 'Validators', to: '/docs/validators/become-a-validator',
   description: 'Registering a validator, key management, day-to-day operations and monitoring.'},
  {title: 'Developers', to: '/docs/developers/json-rpc',
   description: 'JSON-RPC compatibility, system contract interfaces and the ed25519 precompile.'},
  {title: 'API reference', to: '/docs/api/rest-api',
   description: 'REST and nira_* JSON-RPC endpoints, Prometheus metrics and node log formats.'},
];

function Feature({title, description, to}) {
  return (
    <div className={clsx('col col--4')} style={{marginBottom: '2rem'}}>
      <div className="padding-horiz--md">
        <Heading as="h3"><Link to={to}>{title}</Link></Heading>
        <p>{description}</p>
      </div>
    </div>
  );
}

export default function HomepageFeatures() {
  return (
    <section className={styles.features}>
      <div className="container">
        <div className="row">
          {FeatureList.map((props, idx) => <Feature key={idx} {...props} />)}
        </div>
      </div>
    </section>
  );
}
