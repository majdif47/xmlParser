package main

import (
	"encoding/xml"
	"fmt"
	"github.com/PuerkitoBio/goquery"
	"net/http"
	"strings"
)

const (
	cik  = "1045810"
	accn = "0001045810-25-000209"
)

var targets = map[string]string{
	// "cal": "XBRL TAXONOMY EXTENSION CALCULATION LINKBASE DOCUMENT",
	// "lab": "XBRL TAXONOMY EXTENSION LABEL LINKBASE DOCUMENT",
	"ins": "XBRL INSTANCE DOCUMENT",
}

type XBRL struct {
	XMLName  xml.Name      `xml:"xbrl"`
	Contexts []Context     `xml:"context"`
	Units    []Unit        `xml:"unit"`
	Facts    []GenericFact `xml:",any"` // Catch-all for any GAAP or DEI tag
}

type Context struct {
	ID     string `xml:"id,attr"`
	Entity Entity `xml:"entity"`
	Period Period `xml:"period"`
}

type Entity struct {
	Identifier Identifier `xml:"identifier"`
	Segment    *Segment   `xml:"segment,omitempty"`
}

type Identifier struct {
	Scheme string `xml:"scheme,attr"`
	Value  string `xml:",chardata"`
}
type Segment struct {
	ExplicitMembers []ExplicitMember `xml:",any"`
}

type ExplicitMember struct {
	XMLName 	xml.Name
	Dimension string `xml:"dimension,attr"`
	Value     string `xml:",chardata"`
}
type Period struct {
	StartDate string `xml:"startDate"`
	EndDate   string `xml:"endDate"`
	Instant   string `xml:"instant"`
}

type ContextElem struct {
	Cik        string
	IsMember   bool
	Dimension  []string
	ChildLabel []string
	StartDate  string
	EndDate    string
}
type Unit struct {
	ID      string      `xml:"id,attr"`
	Measure string      `xml:"measure,omitempty"` // simple measure
	Divide  *UnitDivide `xml:"divide,omitempty"`  // optional divide for complex units
}

type UnitDivide struct {
	Numerator   []UnitMeasure `xml:"unitNumerator>measure"`
	Denominator []UnitMeasure `xml:"unitDenominator>measure"`
}

type UnitMeasure struct {
	Value string `xml:",chardata"`
}

// GenericFact captures any arbitrary GAAP tag
type GenericFact struct {
	XMLName    xml.Name
	ContextRef string `xml:"contextRef,attr"`
	UnitRef    string `xml:"unitRef,attr"`
	Decimals   string `xml:"decimals,attr"`
	Value      string `xml:",chardata"`
}

type FactRecord struct {
	CIK        string
	Tag        string
	StartDate  string
	EndDate    string
	Value      string
	Unit       string
	IsMember   bool
	Dimensions string
	ChildLabel string
}

func getFilingLink() string {
	accnNoDash := strings.ReplaceAll(accn, "-", "")
	return fmt.Sprintf("https://www.sec.gov/Archives/edgar/data/%s/%s/%s-index.html", cik, accnNoDash, accn)
}
func getLinks(doc *goquery.Document) map[string]string {
	linkMap := make(map[string]string)
	doc.Find("tr").Each(func(i int, s *goquery.Selection) {
		desc := strings.TrimSpace(s.Find("td:nth-child(2)").Text())
		for key, label := range targets {
			if strings.Contains(desc, label) {
				link, exists := s.Find("a").Attr("href")
				if exists {
					fullLink := "https://www.sec.gov" + link
					linkMap[key] = fullLink
				}
			}
		}
	})
	return linkMap
}

func parseXBRLFromURL(url string) (XBRL, error) {
	var doc XBRL
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return doc, err
	}
	req.Header.Set("User-Agent", "Majdi Fahoum contact: majdif47@gmail.com")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return doc, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return doc, fmt.Errorf("failed: %d", resp.StatusCode)
	}

	decoder := xml.NewDecoder(resp.Body)
	if err := decoder.Decode(&doc); err != nil {
		return doc, fmt.Errorf("decode error: %v", err)
	}

	return doc, nil
}

func buildContextMap(doc XBRL) map[string]ContextElem {
	ctxMap := make(map[string]ContextElem)
	for _, ctx := range doc.Contexts {
		elem := ContextElem{
			Cik:        ctx.Entity.Identifier.Value,
			IsMember:   false,
			ChildLabel: nil,
		}

		if ctx.Period.Instant != "" {
			elem.StartDate = ""
			elem.EndDate = ctx.Period.Instant
		} else {
			elem.StartDate = ctx.Period.StartDate
			elem.EndDate = ctx.Period.EndDate
		}

		if ctx.Entity.Segment != nil {
			elem.IsMember = true
			var dims []string
			var labs []string
			for _, m := range ctx.Entity.Segment.ExplicitMembers {
				if m.XMLName.Local != "explicitMember" {
					continue
				}
				dims = append(dims, m.Dimension)
				labs = append(labs, m.Value)
			}
			elem.Dimension = dims
			elem.ChildLabel = labs
		}
		ctxMap[ctx.ID] = elem
	}
	return ctxMap
}

func buildUnitMap(doc XBRL) map[string]string {
	unitMap := make(map[string]string)
	for _, u := range doc.Units {
		if u.Divide != nil {
			var numVals, denVals []string
			for _, n := range u.Divide.Numerator {
				numVals = append(numVals, n.Value)
			}
			for _, d := range u.Divide.Denominator {
				denVals = append(denVals, d.Value)
			}
			unitMap[u.ID] = strings.Join(numVals, "*") + "/" + strings.Join(denVals, "*")
		} else {
			unitMap[u.ID] = u.Measure
		}
	}
	return unitMap
}

func buildFactRecords(doc XBRL, ctxMap map[string]ContextElem, unitMap map[string]string) []FactRecord {
	var records []FactRecord
	for _, fact := range doc.Facts {
		tag := fact.XMLName.Local
		if strings.TrimSpace(fact.Value) == "" || strings.Contains(tag, "TextBlock") {
			continue
		}

		ctx, ok := ctxMap[fact.ContextRef]
		if !ok {
			continue
		}

		unit := ""
		if fact.UnitRef != "" {
			unit = unitMap[fact.UnitRef]
		}

		dims := ""
		if len(ctx.Dimension) > 0 {
			dims = strings.Join(ctx.Dimension, "?")
		}
		childLabs := ""
		if len(ctx.ChildLabel) > 0 {
			childLabs = strings.Join(ctx.ChildLabel,"?")
		}
		record := FactRecord{
			CIK:        ctx.Cik,
			Tag:        tag,
			StartDate:  ctx.StartDate,
			EndDate:    ctx.EndDate,
			Value:      fact.Value,
			Unit:       unit,
			IsMember:   ctx.IsMember,
			Dimensions: dims,
			ChildLabel: childLabs,
		}
		records = append(records, record)
	}
	return records
}

func main() {
	url := getFilingLink()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		fmt.Printf("Err: %v\n", err)
		return
	}
	req.Header.Set("User-Agent", "Majdi Fahoum contact: majdif47@gmail.com")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Printf("Err: %v\n", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		fmt.Printf("Failed: %d\n", resp.StatusCode)
		return
	}

	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		fmt.Printf("Err: %v\n", err)
		return
	}

	linkMap := getLinks(doc)
	docToParse := linkMap["ins"]
	parsedDoc, err := parseXBRLFromURL(docToParse)
	if err != nil {
		fmt.Printf("❌ Failed %s: %v\n", docToParse, err)
	}
	fmt.Printf("Parsed %d facts\n", len(parsedDoc.Facts))

	ctxMap := buildContextMap(parsedDoc)
	unitMap := buildUnitMap(parsedDoc)

	// Build fact records
	facts := buildFactRecords(parsedDoc, ctxMap, unitMap)

	fmt.Printf("Parsed %d facts\n", len(facts))
	for _, f := range facts {
		fmt.Printf("%+v\n", f)
	}
}
