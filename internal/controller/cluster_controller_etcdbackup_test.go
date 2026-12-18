package controller

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/rand"
)

// TestMinioClientFailureBehavior verifies that the Minio client behaves as we expect it to.
func TestMinioClientFailureBehavior(t *testing.T) {
	// expect no error from invalid S3 endpoint creation
	s3Client, err := minio.New("http://invalid.example", &minio.Options{
		Creds:  credentials.NewStaticV4("invalid", "invalid", ""),
		Region: "us-east-1",
		Secure: false,
	})
	require.NoError(t, err, "expected no error when creating S3 client")

	// stat should fail
	testKey := ".connection-test-" + rand.String(16)
	ctx := context.TODO()
	_, err = s3Client.StatObject(ctx, "test-bucket-foo", testKey, minio.StatObjectOptions{})
	require.Error(t, err, "expected an error when statting object with invalid S3 client")
	require.True(
		t,
		minio.IsNetworkOrHostDown(err, false),
		"expected network or host down error for invalid S3 client",
	)
}

// TestAgeLegacyRecipientParsing tests that age recipient parsing works as expected.
func TestAgeLegacyRecipientParsing(t *testing.T) {
	recipients := []string{
		"age12c030mafw7ausdrmknp0hp80zwsekxzxzqxcxmxkh8ax8m57fq7qnvc84n",
		"age1pq1lldpr352w5udrxkfg9v9lj3n00jpexpqskwlfp3vsx7jyar7g2cvfug6gcyktwahhfu4q5d8n0mmq5uk5k6lpg2zqs0zxt9g2g9n7suh0346z9pqk7wrw3c76zwrutvnjg5lf93a98pjmu9kf5gzwns34yjecmmec6r0pxt837fykmss36633zk2jpu3numcmngvn2yxransfpu0x5cktgugcwk9l0kqzmdkf9hlkxsppacalyun8wnsjjy2w3ns669vxsagm2v6h2z6n0tmdj48cwehdyt9pvr3uks2fz82kvj70jnswu3q2udtvha6zkdfz6hx9ysyxlq4k5t2jxfq5amungrd9vrzj543s5m50h6fy0e4hsakxs72jsuescppfwdh9vj4wyqk54hyf6zsthgz32uvqtzcqghq2x2q70zfgu3rcg0fe84ckdf093cks9emauak3lefq223qp8efj0wf4g23em58eqq5cyw8d0fnwhdrzp7m0emeyxcpvhntrpvkswc4gr9lcuja0nxccwghfysgwqgx7vcvx3ttnsssugyxr9g6wca2dc3l84eq9zecdy0qg27kj7z7dzd84an6qngekduvx57k9ayejuvjsshu82xk7934z7ezztlq9ammxpyw7gjqjtnzuts7p527cfv97guc99fd5vdc06mtxhfwzn0vkt3x69uh6h4k3zmsv8jgp705ham5sjsc493kg83sapvk6a7p6g6gy36jzhfzrcwxaq233ghld94tmfgnnkn5wklvvpl6xg8xnxrah7zr2hks4uezj6y7eee8crxy6jyq9qqvu8fqc3a5cat73y2yzd2h5xvd3hkl8qnec69a8v3pc2f0tjrkdyakf29lp79ctnzxen3cyxvsh2vus5gakr66qn5kkcnruhfg6du8qyv8gy2t9e8jqck4z9jggjfs3f6fekglafcylkywzmjsgywwg5srajc7kx2fzuzklff325v7w6gpq5zqf5m93753gvrxtxfkzdxhycs6arcxyltw25pj082uyz792jr2syvlzzuw6eu55mpqvfhcz26gujq5k46d8u5v735xa8j33v3fdp39x6edlx4ysvt6gehlwqz9t24znvmyevj009n27fm7pexhzuylwkj8rafhp2qcvs7qhqxqhqty0xv9eqmgdtg9pe0n49uzr9zuu8vvfjcwqf839vrex4u6gcs4cfgx3k53nupnzaa32pel698p4ppg4gqzeluzawjsw55fjq5puf4pxkg5hydhy5n0q5z69uppr9hxs2gjtxfa9wlk2fqexckfq6ssleeywcpd0y4feapygvzk4969k6ndvlv6cvp3y6tzssndz4xvvhhva8snwqef7nd8fdu08aujktpsy39j3yy47z5c8c9v00898p2993rcs8ldyudjt5qcn39hwmavc3uvvcvx7cxrpt4rk0retsktxdc4ppeq792c7wzdstfd9s4g2uexq4434v5rvffa9lt24v4engd6v4k9sjfpv3f7ryrpw2k9gl3dssq5xu7563tw846hzaxwehk9tpkq4yvzsdm8r7ufcwvdr4r5csj7kflgqc3j7d8eskc0t7xuv3glszxyj5ghun2jws0pphlhq2x0erlgnemc2l9nzp60r86vz7yq6ersre4je33g24nxc0lesyz6avtp9gun7fu27hr5umqrjgte2r28mf6gpfu3xa5y9ec8gxlnaghw9uylpgyej48d3nypqfjdujrzyzze8zmyj5dv69etydjkjp3llmc5h4kkcwqj86hyujj2kg6kct2fydmjjh7cgwas4sqg3zl90ar07v0grwd5h9wndmq9egg8auepvy4ztwrd82vzlhp3rr0desgamg769d0nd58kkxfrptw5nmvl706lym3gd7n4g3lpyxr8ucxzd9e", // post-quantum :(
	}
	recipientsStr := strings.Join(recipients, "\n")

	buf := bytes.NewBufferString(recipientsStr)

	parsed, err := age.ParseRecipients(buf) // nolint:staticcheck // legacy recipient support
	require.NoError(t, err, "expected no error when parsing valid age recipients")
	require.Len(t, parsed, len(recipients), "expected number of parsed recipients to match input")
}
