// The words and the timing of the video. Times in seconds.
const SRC = 'mch_200b2828d9e8fc30ac41', FORK = 'mch_bbf17cbb5af6f820d386', RUN = 'ab4e71233b3f9fc340c15ef03f89e74183bf028f';
const REC = 33; // the recording starts here
// [time in the recording, seconds held still]
const HOLDS = [[5.3, 1.5], [22.5, 2], [28.6, 1], [32.9, 3], [41.8, 1], [50.9, 2], [58.4, 2.5], [60.85, 1.5], [68.1, 1], [84.69, 2.3]];
const T = 176.5;
const SCENES = [['title', 0], ['problem', 6], ['arch', 18.5], ['rec', REC], ['faults', 135.5], ['results', 157.5], ['end', 169.5]];
const TAGS = { title: 'This video has captions and no sound.', rec: 'Recorded on a real Virtax 0.1.21 cluster, 27 December 2026. Nothing cut. Colour, captions and pauses added.', faults: 'Lines from the test logs of the same cluster, 27 and 28 December 2026. Not a screen recording.' };
const PROBLEM = [
  ['Who made this machine, and may I delete it?', 'Commands leave no plan, no diff and no owner.'],
  ['The network dropped. Did the create happen?', 'Try again blindly and you may have two.'],
  ['Which fork came from which Point?', 'Once a fork runs, Virtax no longer reports it.'],
];
const PROBLEM_AT = [1.2, 3.8, 6.4];
const FAULTS = [
  ['We dropped the answer to a create', 'PASS: one object, found again by its labels and kept in state'],
  ['We dropped the answer and cut off the API', 'PASS: reported as unknown, no retry was sent'],
  ['We killed OpenTofu and the provider in mid-create', 'PASS: seven objects, each once, and an empty plan'],
  ['We rebooted the whole server under a live stack', 'No changes. Your infrastructure matches the configuration.'],
];
const FAULTS_AT = [.6, 5.6, 10.6, 15.8];
const RESULTS = [
  ['16 of 16', 'claims proved, with OpenTofu and again with Terraform'],
  ['14 of 14', 'interrupted runs recovered by following the guide'],
  ['16 of 16', 'checks passed under injected faults'],
  ['43 minutes', 'of one 16 vCPU server, for US$0.06 of credits'],
  ['Not tested', 'remote TLS, several hosts, arm64 or macOS, Virtax after 0.1.21'],
];
const RESULTS_AT = [.4, 1.6, 2.8, 4, 5.4];
const END = ['OpenTofu and Terraform provider for Virtax. Apache-2.0.', 'An independent project, built during the Virtax holiday hackathon.', 'Thank you to the Virtax and Boxd teams for the platform,', 'the kernel headers procedure and the sponsored test credits.'];
const CAPTIONS = [
  [0, 'This Redis was started once. It now runs in two machines.'],
  [6, 'Virtax Declarative turns those commands into a file you can plan, review and repair.'],
  [18.5, 'OpenTofu or Terraform reads the file. The provider talks straight to the Virtax control API.'],
  [25.5, 'A Point freezes a machine while it runs. A fork resumes from it, on its own copy of the disk.'],
  [135.5, 'A lost answer: the provider looks for the labels it wrote, and finds the object.'],
  [141.1, 'If it cannot know, it says so. It never sends an uncertain create twice.'],
  [146.1, 'State lost two objects. The next run named them, we imported them, and nothing was duplicated.'],
  [151.3, 'Virtax brought the machines back, and the plan was empty.'],
  [157.5, 'Every number comes from logs that are in the repository, with the scripts that made them.'],
  [169.5, ''],
];
// [time in the recording, caption]
const CASTCAPS = [
  [0, 'A real server. One file declares seven resources, among them a Point and a fork.'],
  [6.75, 'First a network, a disk made from the Redis image, and the source machine.'],
  [19.4, 'We write a value into Redis.'],
  [21.65, 'Redis picks a new run_id at every start. Remember this one.'],
  [23.9, 'Now apply the rest: a Point of the running machine, a copy of its disk, and the fork.'],
  [30.1, 'Another machine, the same run_id. Redis did not start here. It carried on.'],
  [34.4, 'The value we wrote is there too.'],
  [36.65, 'From here on they are apart. Each machine keeps its own writes.'],
  [43.3, 'Plan again: nothing to do.'],
  [47.8, 'Somebody renames the network by hand. The plan shows the drift, and apply repairs it.'],
  [55.05, 'We forget the fork and import it. The file would now replace a running machine: refused.'],
  [59.85, 'Remove the line that Virtax cannot confirm, and the plan is empty.'],
  [62.35, 'A disk grows in place. Shrinking it is refused.'],
  [69.55, 'Destroy removes the seven objects. Then we ask the server what is left, not the state file.'],
  [80.8, 'Only the five objects that were there before. The provider never touched them.'],
];
