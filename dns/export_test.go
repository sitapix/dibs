package dns

import "golang.org/x/net/dns/dnsmessage"

// BuildTestResponse builds a DNS reply for tests: the given rcode, one A
// record per address in answers, and (when soaZone is non-empty) an SOA
// record for that zone in the authority section, as a genuine negative
// answer carries. It panics on failure, which only a malformed soaZone
// can cause.
func BuildTestResponse(rcode dnsmessage.RCode, soaZone string, answers ...[4]byte) []byte {
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	name := dnsmessage.MustNewName("test.example.")
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{
		Response: true, RecursionDesired: true, RecursionAvailable: true, RCode: rcode,
	})
	must(b.StartQuestions())
	must(b.Question(dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}))
	must(b.StartAnswers())
	for _, a := range answers {
		must(b.AResource(dnsmessage.ResourceHeader{Name: name, Class: dnsmessage.ClassINET}, dnsmessage.AResource{A: a}))
	}
	must(b.StartAuthorities())
	if soaZone != "" {
		zone := dnsmessage.MustNewName(soaZone)
		must(b.SOAResource(dnsmessage.ResourceHeader{Name: zone, Class: dnsmessage.ClassINET}, dnsmessage.SOAResource{NS: zone, MBox: zone}))
	}
	msg, err := b.Finish()
	must(err)
	return msg
}
